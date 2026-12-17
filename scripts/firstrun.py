"""What bundle-check.py and npm-check.py share: starting `hitokoma mcp -first-run` as an
assistant does, in a home folder no hub has run in, and checking that the first start sets a
hub up and lists its tools, and that the second just connects."""

import json
import os
import subprocess


def environment(home, **more):
    """This environment for a program whose home folder is home, opening no browser."""
    env = {k: v for k, v in os.environ.items() if not k.startswith("HITOKOMA_")}
    env.update(HOME=str(home), USERPROFILE=str(home), HITOKOMA_NO_OPEN="1", **more)
    return env


def session(argv, env):
    """Runs one MCP session over stdio: initialize, then tools/list. Returns what the server
    says it is, the tool names, and what the program wrote to stderr."""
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
            "clientInfo": {"name": "first-run-check", "version": "0"},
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


def check(program, env, home, version, want, login=""):
    """Starts program, a command line, twice in home, and stops its hub at the end. want is
    the tools it should list; login is how it should tell the owner to sign in, if that's to
    be checked."""
    argv = [*program, "mcp", "-first-run"]
    print("runs:", " ".join(argv), flush=True)
    try:
        info, tools, stderr = session(argv, env)
        if sorted(tools) != sorted(want):
            raise SystemExit(f"the hub lists {sorted(tools)}, not {sorted(want)}")
        if info.get("version") != version:
            raise SystemExit(f"the program is {info.get('version')}, the package {version}")
        if f"To sign in, run: {login}" not in stderr:
            raise SystemExit(f"the first start doesn't say how to sign in ({login}):\n{stderr}")
        if "#t=" in stderr:
            raise SystemExit("the first start wrote a sign-in link")
        if not (home / ".hitokoma").is_dir():
            raise SystemExit("no hub was set up in the home folder")
        print(f"first start: a hub set up, {len(tools)} tools", flush=True)
        _, tools, stderr = session(argv, env)
        if stderr.strip():
            raise SystemExit(f"the second start wrote:\n{stderr}")
        print(f"second start: connected, {len(tools)} tools", flush=True)
    finally:
        subprocess.run([*program, "stop"], env=env, check=False, timeout=60)
