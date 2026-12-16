"""The stand-in ticket system, and the headline the demo sends with each run."""

from datetime import UTC, datetime, timedelta
from itertools import pairwise

import tickets
from tickets import headline


def incident(severity: str, minutes: int) -> dict:
    return {"title": "x", "severity": severity, "open_minutes": minutes, "ticket_url": "https://t"}


def test_counts_the_worst_severity_and_the_oldest():
    incidents = [incident("SEV3", 24 * 60), incident("SEV2", 300), incident("SEV1", 42)]
    assert headline(incidents) == "3 incidents are open, 1 of them SEV1; the oldest for 1 day"


def test_ages_read_as_minutes_hours_or_days():
    assert headline([incident("SEV2", 42)]) == "1 incident is open, SEV2, for 42 min"
    assert headline([incident("SEV2", 3 * 60 + 10)]) == "1 incident is open, SEV2, for 3 h"
    assert headline([incident("SEV2", 3 * 24 * 60)]) == "1 incident is open, SEV2, for 3 days"


def test_nothing_open():
    assert headline([]) == "No incidents are open"


def test_acknowledging_is_safe_to_do_twice(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)  # the demo keeps its state where it runs
    assert tickets.acknowledge("INC-2041")
    assert tickets.acknowledge("INC-2041")  # a message handed out twice changes nothing
    assert not tickets.acknowledge("INC-9999")  # not one of ours
    assert not tickets.acknowledge("Checkout errors")  # a value from the page, but not an id
    assert tickets.acknowledged() == ["INC-2041"]
    by_id = {i["id"]: i for i in tickets.open_incidents()}
    assert by_id["INC-2041"]["acknowledged"] is True
    assert "acknowledged" not in by_id["INC-2038"]


def test_the_last_day_counts_what_is_open_now(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    noon = datetime(2026, 11, 25, 12, 0, tzinfo=UTC)
    days = tickets.by_day(noon)
    assert len(days) == 14
    assert days[0] == {"day": "Nov 12", "opened": 3, "resolved": 0, "open": 3}
    # Three of the four opened today, and one yesterday.
    assert days[-2:] == [
        {"day": "Nov 24", "opened": 2, "resolved": 3, "open": 1},
        {"day": "Nov 25", "opened": 4, "resolved": 1, "open": 4},
    ]
    assert days[-1]["open"] == len(tickets.open_incidents(noon))
    # Each day's count follows from the day before.
    for before, day in pairwise(days):
        assert day["open"] == before["open"] + day["opened"] - day["resolved"]


def test_the_days_agree_with_the_incidents_at_any_hour_and_on_any_later_day(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    # Early in the day all four opened yesterday: still four open, never fewer than none.
    early = datetime(2026, 11, 25, 0, 20, tzinfo=UTC)
    days = tickets.by_day(early)
    assert [d["open"] for d in days[-2:]] == [4, 4]
    assert all(d["open"] >= 0 for d in days)
    assert days[-2]["day"] == "Nov 24" and days[-2]["opened"] == 5

    # Later runs keep the days that passed as they were, and add quiet ones.
    for later in (3, 15):
        now = early + timedelta(days=later)
        again = tickets.by_day(now)
        assert len(again) == 14
        assert again[-1] == {"day": f"{now:%b} {now.day}", "opened": 0, "resolved": 0, "open": 4}
        if later < 14:
            assert again[: 14 - later] == days[later:]
    # Everything in the earlier two weeks is resolved: only the four above are open.
    assert sum(o for o, _ in tickets.EARLIER) == sum(r for _, r in tickets.EARLIER)


def test_an_incident_opened_seconds_before_midnight_keeps_its_day(tmp_path, monkeypatch):
    monkeypatch.chdir(tmp_path)
    # The newest incident opened at 23:59:50. A run 25 seconds later sends it as open one
    # whole minute less, which would put its opening after midnight: the days must not move.
    first = datetime(2026, 11, 25, 0, 41, 50, tzinfo=UTC)
    days = tickets.by_day(first)
    assert tickets.by_day(first + timedelta(seconds=25)) == days
    assert days[-2]["day"] == "Nov 24" and days[-1] == {
        "day": "Nov 25",
        "opened": 0,
        "resolved": 0,
        "open": 4,
    }


def test_the_sample_fits_what_a_run_sends(tmp_path, monkeypatch):
    import demo

    monkeypatch.chdir(tmp_path)
    sample = demo.sample_data()
    assert not tickets.STATE.exists()  # the sample starts no clock: the first run does
    run = tickets.open_incidents()
    assert {i["id"] for i in sample["incidents"]} == {i["id"] for i in run}
    assert sample["headline"].startswith("4 incidents are open")
    assert len(sample["by_day"]) == 14 and sample["by_day"][-1]["open"] == 4
