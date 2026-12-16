#!/usr/bin/env python3
"""Wait for the owner's next message on a Hitokoma page, print it, and exit.

    listen.py PAGE [--action NAME ...]

Run it in the background: it exits when one message arrives and prints it as one line of
JSON (id, text, or action and item, history). Answer it, then run it again.

The hub hands out chat messages and each button's answers separately, and a wait on chat
doesn't end for a button's answer. So with --action, it waits on chat 10 seconds at a
time and checks every action between waits; without, 45 seconds at a time. While it
waits on chat, the page's chat tells the owner you're listening. It takes one message at
a time: each one collected is yours for two minutes, then it can be handed out again.

Exit codes: 0 a message arrived, 1 the hub refused (no such page, a bad action name),
2 no hub answered (or answered with a server error) three times running.
"""

import argparse
import json
import sys
import time
import urllib.parse

from hk import Hub, Refused, Unreachable

CHAT_WAIT = 45  # the hub waits up to 50 seconds
CHAT_WAIT_WITH_ACTIONS = 10  # how long a button's answer can wait to be seen
TRIES = 3


def collect(hub: Hub, page: str, action: str | None, wait: int) -> dict | None:
    query = {"limit": 1, "wait": wait}
    if action:
        query["action"] = action
    path = f"/api/v1/pages/{urllib.parse.quote(page, safe='')}/messages/collect?"
    messages = json.loads(hub.call("POST", path + urllib.parse.urlencode(query))[1])["messages"]
    return messages[0] if messages else None


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("page", help="the page's name")
    parser.add_argument(
        "--action", action="append", default=[], help="a button's action to collect too"
    )
    args = parser.parse_args()
    wait = CHAT_WAIT_WITH_ACTIONS if args.action else CHAT_WAIT
    failures = 0
    try:
        hub = Hub()
        while True:
            try:
                for action in args.action:
                    if msg := collect(hub, args.page, action, 0):
                        break
                else:
                    msg = collect(hub, args.page, None, wait)
                failures = 0
            except (Unreachable, Refused) as err:
                # A refusal is final, unless it's a server error (a proxy's 502, a restart).
                if isinstance(err, Refused) and (err.status or 0) < 500:
                    raise
                failures += 1
                if failures >= TRIES:
                    raise Unreachable(str(err)) from None
                time.sleep(5)
                continue
            if msg:
                print(json.dumps(msg))
                print(
                    f"Reply: hk.py request POST /api/v1/messages/{msg['id']}/reply - "
                    'with {"text": ...}',
                    file=sys.stderr,
                )
                return 0
    except Refused as err:
        print(err, file=sys.stderr)
        return 1
    except Unreachable as err:
        print(err, file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
