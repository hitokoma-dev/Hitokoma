#!/usr/bin/env python3
"""Starts Hitokoma's MCP bundle the way Claude Desktop does, and checks it works: unpacked
with every file readable and writable by its owner alone, as Claude Desktop on macOS
unpacks one, then run with the command line its manifest gives this system, in a home
folder no hub has run in. The first start sets a hub up and lists the hub's tools over
standard input and output; the second just connects. The hub is stopped at the end.

    python3 scripts/bundle-check.py build/hitokoma-mcp.mcpb
"""

import json
import os
import pathlib
import subprocess
import sys
import tempfile
import zipfile

PLATFORMS = {"darwin": "darwin", "win32": "win32", "linux": "linux"}


def unpack(bundle, into):
    """Unpacks the bundle with no execute bit on any file."""
    with zipfile.ZipFile(bundle) as z:
        for info in z.infolist():
            to = into / info.filename
            to.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
            to.write_bytes(z.read(info))
            to.chmod(0o600)


def command_line(manifest, folder):
    """The command and arguments the manifest gives this system, with ${__dirname} filled in."""
    config = manifest["server"]["mcp_config"]
    platform = PLATFORMS[sys.platform]
    override = config.get("platform_overrides", {}).get(platform, {})
    command = override.get("command", config["command"])
    args = override.get("args", config.get("args", []))
    fill = lambda s: s.replace("${__dirname}", str(folder))  # noqa: E731
    return [fill(command)] + [fill(a) for a in args]


def session(argv, env):
    """Runs one MCP session over stdio: initialize, then tools/list. Returns the tool names
    and what the program wrote to stderr."""
    proc = subprocess.Popen(
        argv,
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
        text=True,
        encoding="utf-8",
    )

    def call(id, method, params):
        proc.stdin.write(
            json.dumps({"jsonrpc": "2.0", "id": id, "method": method, "params": params}) + "\n"
        )
        proc.stdin.flush()
        line = proc.stdout.readline()
        if not line:
            proc.kill()
            raise SystemExit(f"{method}: no answer. stderr:\n{proc.stderr.read()}")
        answer = json.loads(line)
        if "error" in answer:
            raise SystemExit(f"{method}: {answer['error']}")
        return answer["result"]

    init = call(
        1,
        "initialize",
        {
            "protocolVersion": "2025-06-18",
            "capabilities": {},
            "clientInfo": {"name": "bundle-check", "version": "0"},
        },
    )
    proc.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n")
    proc.stdin.flush()
    tools = [t["name"] for t in call(2, "tools/list", {})["tools"]]
    proc.stdin.close()
    stderr = proc.stderr.read()
    if proc.wait(timeout=30) != 0:
        raise SystemExit(f"the program ended with {proc.returncode}. stderr:\n{stderr}")
    return init["serverInfo"], tools, stderr


def main():
    bundle = pathlib.Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory() as tmp:
        folder, home = pathlib.Path(tmp, "bundle"), pathlib.Path(tmp, "home")
        home.mkdir()
        unpack(bundle, folder)
        manifest = json.loads((folder / "manifest.json").read_text(encoding="utf-8"))
        argv = command_line(manifest, folder)
        env = {k: v for k, v in os.environ.items() if not k.startswith("HITOKOMA_")}
        env.update(HOME=str(home), USERPROFILE=str(home), HITOKOMA_NO_OPEN="1")
        print("runs:", " ".join(argv))
        try:
            info, tools, stderr = session(argv, env)
            want = sorted(t["name"] for t in manifest["tools"])
            if sorted(tools) != want:
                raise SystemExit(f"the hub lists {sorted(tools)}, the manifest {want}")
            if info.get("version") != manifest["version"]:
                raise SystemExit(
                    f"the program is {info.get('version')}, the bundle {manifest['version']}"
                )
            if "To sign in, run: " not in stderr:
                raise SystemExit(f"the first start doesn't say how to sign in:\n{stderr}")
            if "#t=" in stderr:
                raise SystemExit("the first start wrote a sign-in link")
            if not (home / ".hitokoma").is_dir():
                raise SystemExit("no hub was set up in the home folder")
            print(f"first start: a hub set up, {len(tools)} tools")
            _, tools, stderr = session(argv, env)
            if stderr.strip():
                raise SystemExit(f"the second start wrote:\n{stderr}")
            print(f"second start: connected, {len(tools)} tools")
        finally:
            stop = [*argv[:-2], "stop"]
            subprocess.run(stop, env=env, check=False, timeout=60)


if __name__ == "__main__":
    main()
