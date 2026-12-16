"""An agent's code, as the README of the Python package has it: send a run's data, then
answer the owner's messages as they arrive.

e2e/tests/chat.spec.ts runs it against the hub under test, with the hub's address and key
and the page's name in the environment. It stops after the first message, and prints what
it was given as a line of JSON for the test to read.
"""

import json
import os
from datetime import UTC, datetime

from hitokoma import Hub

with Hub(os.environ["HITOKOMA_URL"], os.environ["HITOKOMA_KEY"]) as hub:
    page = hub.page(os.environ["HITOKOMA_PAGE"])
    before = page.get()
    page.push(
        {"incidents": [{"id": "INC-7001", "title": "Sent by the Python package"}]},
        data_as_of=datetime.now(UTC),
        change_note="From Python.",
    )
    after = page.get()
    for msg in page.listen(wait=20):
        msg.reply(f"The package heard: {msg.text}")
        print(
            json.dumps(
                {
                    "sample_before": "data" not in before,
                    "data_after": after.get("data"),
                    "id": msg.id,
                    "page": msg.page,
                    "page_title": msg.page_title,
                    "text": msg.text,
                    "action": msg.action,
                    "history": [h["text"] for h in msg.history],
                }
            )
        )
        break
