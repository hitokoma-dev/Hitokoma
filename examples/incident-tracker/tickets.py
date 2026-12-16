"""A stand-in for your ticket system: four open incidents, and the two weeks before them.

The first run records when each incident opened, so on every later run they've been
open a little longer, and the page's data changes. Their ticket addresses are stand-ins
on tickets.example.com: they don't lead anywhere. In your setup they'd be your own.
"""

import json
from datetime import UTC, datetime, timedelta
from pathlib import Path

# Kept where you run the demo: when each incident opened, and which were acknowledged (a
# file of its own, so the first's format never changes).
STATE = Path(".tickets.json")
ACKNOWLEDGED = Path(".acknowledged.json")

# The incidents, in the order they arrive (not sorted): title, severity, minutes open
# when the demo starts, ticket.
INCIDENTS = [
    ("Search lag", "SEV3", 24 * 60, "INC-2035"),
    ("Email delays", "SEV2", 5 * 60, "INC-2038"),
    ("Slow logins, EU", "SEV2", 3 * 60, "INC-2040"),
    ("Checkout errors", "SEV1", 42, "INC-2041"),
]

# The two weeks up to the day the newest incident opened, oldest day first: how many
# incidents opened, and how many were resolved. All of these are resolved by now (both
# columns add up to 35), so what's open is the incidents above and nothing else.
EARLIER = [
    (3, 0),
    (4, 2),
    (2, 3),
    (1, 1),
    (5, 2),
    (6, 4),
    (3, 4),
    (2, 4),
    (3, 4),
    (1, 3),
    (1, 2),
    (2, 2),
    (1, 3),
    (1, 1),
]


def _when_new(now: datetime) -> dict[str, datetime]:
    """When each incident opened, for a demo that starts now."""
    return {title: now - timedelta(minutes=minutes) for title, _, minutes, _ in INCIDENTS}


def _opened_at(now: datetime) -> dict[str, datetime]:
    if STATE.exists():
        saved = json.loads(STATE.read_text())
        return {title: datetime.fromisoformat(at) for title, at in saved.items()}
    opened = _when_new(now)
    STATE.write_text(json.dumps({title: at.isoformat() for title, at in opened.items()}))
    return opened


def acknowledged() -> list[str]:
    """The ids of the incidents that were acknowledged."""
    return json.loads(ACKNOWLEDGED.read_text()) if ACKNOWLEDGED.exists() else []


def acknowledge(incident_id: str) -> bool:
    """Records that an incident was acknowledged. False if it isn't open. Doing it twice
    is harmless."""
    if incident_id not in {ticket for *_, ticket in INCIDENTS}:
        return False
    done = acknowledged()
    if incident_id not in done:
        ACKNOWLEDGED.write_text(json.dumps([*done, incident_id]))
    return True


def restore_acknowledged(done: list[str]) -> None:
    """Puts back what acknowledged() returned, after a run that couldn't send the data."""
    ACKNOWLEDGED.write_text(json.dumps(done))


def open_incidents(now: datetime | None = None) -> list[dict]:
    """The open incidents right now, in the shape schema.json declares."""
    now = now or datetime.now(UTC)
    opened = _opened_at(now)
    done = acknowledged()
    incidents = []
    for title, severity, _, ticket in INCIDENTS:
        incident = {
            "id": ticket,
            "title": title,
            "severity": severity,
            "open_minutes": int((now - opened[title]).total_seconds() // 60),
            "ticket_url": f"https://tickets.example.com/{ticket}",
        }
        if ticket in done:
            incident["acknowledged"] = True
        incidents.append(incident)
    return incidents


def by_day(now: datetime | None = None, sample: bool = False) -> list[dict]:
    """The last 14 days, oldest first: how many incidents opened and were resolved each
    day, and how many were open at its end. The open incidents are counted on the day
    each opened, on top of EARLIER, so the last day's count is what's open now. For the
    page's sample they opened as in a demo that starts now, and nothing is recorded."""
    now = now or datetime.now(UTC)
    opened = _when_new(now) if sample else _opened_at(now)
    # The days come from the times recorded, not from the minutes a run sends: those are
    # rounded, and an incident opened seconds before midnight would change its day.
    began = [at.astimezone(UTC).date() for at in opened.values()]
    today = now.astimezone(UTC).date()
    # EARLIER ends on the day the newest incident opened, which is the same day on every
    # run: yesterday's figures don't change tomorrow.
    first = max(began) - timedelta(days=len(EARLIER) - 1)
    days, still_open = [], 0
    for n in range((today - first).days + 1):
        day = first + timedelta(days=n)
        opened_then, resolved = EARLIER[n] if n < len(EARLIER) else (0, 0)
        opened_then += began.count(day)
        still_open += opened_then - resolved
        days.append(
            {
                "day": f"{day:%b} {day.day}",
                "opened": opened_then,
                "resolved": resolved,
                "open": still_open,
            }
        )
    return days[-14:]


def age(minutes: int) -> str:
    """How long, as the headline says it: "42 min", "5 h", "1 day"."""
    if minutes < 60:
        return f"{minutes} min"
    if minutes < 24 * 60:
        return f"{minutes // 60} h"
    days = minutes // (24 * 60)
    return f"{days} day" if days == 1 else f"{days} days"


def headline(incidents: list[dict]) -> str:
    """The page's conclusion for this run, from the incidents themselves: how many are
    open, how many at the worst severity, and how long the oldest has been open."""
    if not incidents:
        return "No incidents are open"
    worst = min(i["severity"] for i in incidents)  # SEV1 is the most severe
    at_worst = sum(1 for i in incidents if i["severity"] == worst)
    oldest = age(max(i["open_minutes"] for i in incidents))
    if len(incidents) == 1:
        return f"1 incident is open, {worst}, for {oldest}"
    count = len(incidents)
    return f"{count} incidents are open, {at_worst} of them {worst}; the oldest for {oldest}"
