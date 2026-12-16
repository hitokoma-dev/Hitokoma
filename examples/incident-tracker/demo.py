"""What the demo's scripts share: the hub, and the page's name.

On the hub's own machine there is nothing to set: the scripts find the hub and its key in
its data folder. For a hub elsewhere, set HITOKOMA_URL and HITOKOMA_KEY.
"""

import os
import sys
from pathlib import Path

from hitokoma import HitokomaError, Hub

HERE = Path(__file__).parent

# The page's name is its address on the hub and how every script finds it. It's the
# agent's own name, so the page an assistant makes when asked for "open incidents" (which
# it names open-incidents, in a shape of its own) is left alone.
AGENT = "incident-tracker"
PAGE = os.environ.get("HITOKOMA_PAGE", AGENT)


def command(script: str) -> str:
    """How to run another of the demo's scripts on this same page."""
    if PAGE == AGENT:
        return f"uv run {script}"
    return f"HITOKOMA_PAGE={PAGE} uv run {script}"


def hub() -> Hub:
    """The hub: this machine's, or the one HITOKOMA_URL and HITOKOMA_KEY name."""
    try:
        return Hub()
    except HitokomaError as e:
        sys.exit(str(e))


def sample_data() -> dict:
    """Realistic data in the page's shape: what it shows until the first run sends more."""
    import tickets

    incidents = [
        {
            "id": ticket,
            "title": title,
            "severity": severity,
            "open_minutes": minutes,
            "ticket_url": f"https://tickets.example.com/{ticket}",
        }
        for title, severity, minutes, ticket in tickets.INCIDENTS
    ]
    incidents[0]["acknowledged"] = True
    return {
        "headline": tickets.headline(incidents),
        "incidents": incidents,
        "by_day": tickets.by_day(sample=True),
    }
