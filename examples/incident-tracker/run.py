"""One run of the incident tracker's code: read the open incidents, send them to the page.

    uv run run.py              # once
    uv run run.py --every 15   # every 15 minutes, until Ctrl-C

No model is called: the page's layout was written once, and each run only sends data.
The page is "incident-tracker", or the name in HITOKOMA_PAGE.
"""

import argparse
import sys
import time
from datetime import UTC, datetime, timedelta

from hitokoma import HitokomaError, Message, Page

import demo
import tickets


def acknowledgements(page: Page) -> list[tuple[Message, str]]:
    """The Acknowledge buttons pressed since the last run: records each, and returns the
    reply for each, sent once the page shows it. The hub hands them out in batches, so it
    asks until none are left."""
    replies = []
    batch = page.messages(action="acknowledge")
    while batch:
        for msg in batch:
            if msg.item and tickets.acknowledge(msg.item):
                text = f"Acknowledged {msg.item}; the page shows it."
            else:
                text = f"{msg.item or 'That incident'} isn't open any more."
            replies.append((msg, text))
        batch = page.messages(action="acknowledge")
    return replies


def send(page: Page, every: int | None) -> None:
    """Sends the data, with the acknowledgements waiting now."""
    before = tickets.acknowledged()
    try:
        answered = acknowledgements(page)
    except HitokomaError as e:
        tickets.restore_acknowledged(before)
        sys.exit(f"The hub refused: {e}")
    now = datetime.now(UTC)
    incidents = tickets.open_incidents(now)
    # When the code runs on a schedule, the hub learns when to expect the next run.
    due = now + timedelta(minutes=every) if every else None
    try:
        data = {
            "headline": tickets.headline(incidents),
            "incidents": incidents,
            "by_day": tickets.by_day(now),
        }
        page.push(data, data_as_of=now, next_update_due=due)
    except HitokomaError as e:
        # Nothing was sent, so nothing was acknowledged: the answers are handed out again,
        # and the next run tries once more.
        tickets.restore_acknowledged(before)
        # The hub's message says what to do, such as writing the page first.
        sys.exit(f"The hub refused the data: {e}")
    print(f"Sent {len(incidents)} open incidents at {now.astimezone():%H:%M}.")
    # Replies go after the data, so the open page shows the acknowledgement first.
    for msg, text in answered:
        try:
            msg.reply(text)
        except HitokomaError as e:
            if e.status != 409:  # 409: answered already
                raise
        print(f"Answered message {msg.id}.")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--every", type=int, metavar="MINUTES", help="repeat every MINUTES minutes")
    args = parser.parse_args()
    with demo.hub() as hub:
        page = hub.page(demo.PAGE)
        send(page, args.every)
        while args.every:
            time.sleep(args.every * 60)
            send(page, args.every)


if __name__ == "__main__":
    main()
