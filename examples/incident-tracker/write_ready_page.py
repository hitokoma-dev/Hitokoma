"""Write the incident tracker's page without a model: for trying the demo with no model key.

It sends page.tsx to the hub with one request, as an agent's create_page call would, with
the same data shape and sample. The page is live at once and shows its sample.

    uv run write_ready_page.py

write_page.py has a model write the page instead.
"""

import json
import sys

from hitokoma import HitokomaError

import demo


def main() -> None:
    body = {
        "name": demo.PAGE,
        "agent": demo.AGENT,
        "title": "Open incidents",
        "style": "monitor",
        "source": (demo.HERE / "page.tsx").read_text(),
        "data_schema": json.loads((demo.HERE / "schema.json").read_text()),
        "sample_data": demo.sample_data(),
    }
    with demo.hub() as hub:
        try:
            answer = hub.request("POST", "/api/v1/pages", json=body, timeout=60)
        except HitokomaError as e:
            sys.exit(f"The hub refused the page: {e}")
    for warning in answer.get("warnings") or []:
        print(f"Warning: {warning}")
    print(f"The page is live: {answer['page_url']}")
    print(f"It shows its sample. Send it data with: {demo.command('run.py')}")


if __name__ == "__main__":
    main()
