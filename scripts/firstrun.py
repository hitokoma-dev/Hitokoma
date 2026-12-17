"""What bundle-check.py and npm-check.py share: starting `hitokoma mcp -first-run` as an
assistant does, in a home folder no hub has run in, and checking that the first start sets a
hub up and lists its tools, and that the second just connects."""

import contextlib
import http.cookiejar
import json
import os
import signal
import sqlite3
import subprocess
import threading
import urllib.error
import urllib.parse
import urllib.request

# How long a session may take, npm's own work included.
WITHIN = 180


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
        # Not this checkout: npx looks in the project it's run in first, and this one is
        # named hitokoma too.
        cwd=env["HOME"],
        text=True,
        encoding="utf-8",
        start_new_session=True,
    )

    def end():
        """Ends the command and what it started, so that nothing here waits for them."""
        if os.name == "nt":
            subprocess.run(["taskkill", "/T", "/F", "/PID", str(proc.pid)], check=False)
        else:
            with contextlib.suppress(ProcessLookupError):
                os.killpg(proc.pid, signal.SIGKILL)

    late = threading.Timer(WITHIN, end)
    late.start()
    try:
        return talk(proc, end)
    except BaseException:
        end()
        proc.wait()
        raise
    finally:
        late.cancel()


def talk(proc, end):
    """The session itself, with the command running as proc, and end to end it."""

    def call(id, method, params):
        proc.stdin.write(
            json.dumps({"jsonrpc": "2.0", "id": id, "method": method, "params": params}) + "\n"
        )
        proc.stdin.flush()
        line = proc.stdout.readline()
        if not line:
            end()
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


def address(home):
    """Where the hub in home answers."""
    with sqlite3.connect(home / ".hitokoma" / "hitokoma.db") as db:
        (url,) = db.execute("SELECT value FROM settings WHERE name = 'public_url'").fetchone()
    db.close()
    return url


def signed_in(program, env, home):
    """The hub's home page, as its owner gets it with the link `hitokoma login` prints."""
    login = [*program, "login"]
    said = subprocess.run(
        login, env=env, cwd=env["HOME"], check=True, timeout=60, capture_output=True, text=True
    )
    token = said.stdout.split("#t=")[1].strip()
    cookies = urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar())
    form = urllib.parse.urlencode({"t": token}).encode()
    browser = urllib.request.build_opener(cookies)
    return browser.open(address(home) + "/signin", form, timeout=10).read().decode()


def hub(home):
    """The hub in home: its process, its version, and its sign-in screen, which anyone gets."""
    data, url = home / ".hitokoma", address(home)
    health = json.load(urllib.request.urlopen(url + "/healthz", timeout=10))
    try:
        screen = urllib.request.urlopen(url, timeout=10).read()
    except urllib.error.HTTPError as refused:
        screen = refused.read()
    return (data / "pid").read_text(encoding="utf-8"), health["version"], screen.decode()


def check(program, env, home, version, want, login="", connect=""):
    """Starts program, a command line, twice in home, and stops its hub at the end. want is
    the tools it should list; login is how it should tell the owner to sign in, and connect
    how its empty home page says to connect an assistant, if those are to be checked."""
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
        pid, runs, screen = hub(home)
        if runs != version:
            raise SystemExit(f"the hub is {runs}, the package {version}")
        if login and f">{login.strip()}</code>" not in screen:
            raise SystemExit(f"the sign-in screen doesn't say to run {login}:\n{screen}")
        if connect and connect not in signed_in(program, env, home):
            raise SystemExit(f"the home page doesn't say to run {connect}")
        print(f"first start: a hub set up, {len(tools)} tools", flush=True)
        info, tools, stderr = session(argv, env)
        if stderr.strip():
            raise SystemExit(f"the second start wrote:\n{stderr}")
        if sorted(tools) != sorted(want) or info.get("version") != version:
            raise SystemExit(f"the second start: {info}, {tools}")
        if hub(home)[0] != pid:
            raise SystemExit("the second start has another hub: the first one didn't stay")
        print(f"second start: connected, {len(tools)} tools", flush=True)
    finally:
        subprocess.run([*program, "stop"], env=env, cwd=env["HOME"], check=False, timeout=60)
