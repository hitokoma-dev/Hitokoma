#!/usr/bin/env python3
"""Starts Hitokoma's MCP bundle the way Claude Desktop does, and checks it works: unpacked
with every file readable and writable by its owner alone, as Claude Desktop on macOS
unpacks one, then run with the command line its manifest gives this system, in a home
folder no hub has run in. The first start sets a hub up and lists the hub's tools over
standard input and output; the second just connects. The hub is stopped at the end.

    python3 scripts/bundle-check.py build/hitokoma-mcp.mcpb
"""

import json
import pathlib
import sys
import tempfile
import zipfile

import firstrun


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
    override = config.get("platform_overrides", {}).get(sys.platform, {})
    command = override.get("command", config["command"])
    args = override.get("args", config.get("args", []))
    return [word.replace("${__dirname}", str(folder)) for word in [command, *args]]


def main():
    bundle = pathlib.Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory() as tmp:
        folder, home = pathlib.Path(tmp, "bundle"), pathlib.Path(tmp, "home")
        home.mkdir()
        unpack(bundle, folder)
        manifest = json.loads((folder / "manifest.json").read_text(encoding="utf-8"))
        argv = command_line(manifest, folder)
        if argv[-2:] != ["mcp", "-first-run"]:
            raise SystemExit(f"the manifest runs {argv}")
        firstrun.check(
            argv[:-2],
            firstrun.environment(home),
            home,
            manifest["version"],
            [t["name"] for t in manifest["tools"]],
        )


if __name__ == "__main__":
    main()
