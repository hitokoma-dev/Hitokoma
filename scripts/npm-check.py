#!/usr/bin/env python3
"""Installs Hitokoma's npm packages as a person or an assistant would, and checks they work,
before npm has them: a stand-in for npm's registry on this machine serves the packed files,
and the real npm and npx install from it, in a home folder and a cache of their own. Both
ways in are checked: `npx hitokoma mcp -first-run`, and `npm install -g hitokoma`.

    python3 scripts/npm-check.py build/npm-packed
"""

import base64
import hashlib
import http.server
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tarfile
import tempfile
import threading
import urllib.parse

import firstrun

ROOT = pathlib.Path(__file__).resolve().parent.parent


def packages(folder):
    """The packed files in folder: each one's package.json and its bytes, by name."""
    found = {}
    for file in sorted(folder.glob("*.tgz")):
        with tarfile.open(file) as tar:
            described = json.load(tar.extractfile("package/package.json"))
        found[described["name"]] = (described, file.read_bytes())
    return found


def registry(found):
    """Serves the packages as npm's registry does, on a free port. Returns its address."""

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            path = urllib.parse.unquote(self.path.split("?")[0]).lstrip("/")
            name = path.removeprefix("file/")
            if name not in found:
                self.send_error(404)
                return
            described, packed = found[name]
            if path != name:
                self.answer("application/octet-stream", packed)
                return
            sha512 = base64.b64encode(hashlib.sha512(packed).digest()).decode()
            dist = {"tarball": f"{address}/file/{name}", "integrity": f"sha512-{sha512}"}
            version = described["version"]
            about = {
                "name": name,
                "dist-tags": {"latest": version},
                "versions": {version: {**described, "dist": dist}},
            }
            self.answer("application/json", json.dumps(about).encode())

        def answer(self, kind, body):
            self.send_response(200)
            self.send_header("Content-Type", kind)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *args):
            pass

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    address = f"http://127.0.0.1:{server.server_port}"
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return address


def main():
    found = packages(pathlib.Path(sys.argv[1]))
    version = found["hitokoma"][0]["version"]
    manifest = json.loads((ROOT / "packaging/mcpb/manifest.json").read_text(encoding="utf-8"))
    tools = [t["name"] for t in manifest["tools"]]
    # Windows can't delete a program that has only just ended.
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as tmp:
        tmp = pathlib.Path(tmp).resolve()
        npm = {
            "npm_config_registry": registry(found),
            "npm_config_cache": str(tmp / "cache"),
            "npm_config_prefix": str(tmp / "global"),
            "npm_config_userconfig": str(tmp / "npmrc"),
            "npm_config_update_notifier": "false",
            "npm_config_audit": "false",
            "npm_config_fund": "false",
        }

        home = tmp / "npx-home"
        home.mkdir()
        npx = [shutil.which("npx"), "-y", "hitokoma"]
        login = f"npx -y hitokoma@{version} login\n"
        env = firstrun.environment(home, **npm)
        shell = "cmd /c " if os.name == "nt" else ""
        connect = f"claude mcp add -s user hitokoma -- {shell}npx -y hitokoma@{version} mcp"
        firstrun.check(npx, env, home, version, tools, login, connect)

        home = tmp / "global-home"
        home.mkdir()
        bin = tmp / "global" if os.name == "nt" else tmp / "global" / "bin"
        npm["PATH"] = str(bin) + os.pathsep + os.environ["PATH"]
        env = firstrun.environment(home, **npm)
        (tmp / "global" / "lib").mkdir(parents=True)  # npm 10 and earlier expect it
        install = [shutil.which("npm"), "install", "-g", f"hitokoma@{version}"]
        subprocess.run(install, env=env, check=True, timeout=300)
        program = [shutil.which("hitokoma", path=str(bin))]
        firstrun.check(program, env, home, version, tools, "hitokoma login\n", ">hitokoma setup<")


if __name__ == "__main__":
    main()
