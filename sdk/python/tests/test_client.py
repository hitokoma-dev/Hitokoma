import json
from dataclasses import dataclass
from datetime import UTC, date, datetime, timedelta, timezone

import httpx
import pytest

from hitokoma import HitokomaError, Hub

AS_OF = datetime(2026, 11, 16, 9, 0, tzinfo=UTC)


def hub_replying(status=200, body=None, seen=None, key="hk_test"):
    """A Hub whose requests go to a fake hub that records them and replies."""

    def handle(request: httpx.Request) -> httpx.Response:
        if seen is not None:
            seen.append(request)
        return httpx.Response(status, json=body if body is not None else {"name": "open-incidents"})

    return Hub("https://hub.example.com/", key=key, transport=httpx.MockTransport(handle))


class FakeModel:
    """Stands in for a Pydantic model: anything with model_dump(mode="json")."""

    def __init__(self, **fields):
        self.fields = fields

    def model_dump(self, mode="python"):
        assert mode == "json"
        return dict(self.fields)


@dataclass
class Row:
    title: str
    seen: date


def test_push_sends_the_data_with_the_key():
    seen = []
    with hub_replying(seen=seen) as hub:
        hub.page("open-incidents").push(
            {
                "incidents": [
                    FakeModel(title="Checkout errors", open_minutes=42),
                    Row("Search lag", date(2026, 11, 15)),
                ]
            },
            data_as_of=AS_OF,
            run_status="partial",
            next_update_due=AS_OF + timedelta(days=7),
            change_note="Search lag is new.",
        )
    (request,) = seen
    assert request.method == "PUT"
    assert str(request.url) == "https://hub.example.com/api/v1/pages/open-incidents/data"
    assert request.headers["Authorization"] == "Bearer hk_test"
    assert json.loads(request.content) == {
        "data": {
            "incidents": [
                {"title": "Checkout errors", "open_minutes": 42},
                {"title": "Search lag", "seen": "2026-11-15"},
            ]
        },
        "data_as_of": "2026-11-16T09:00:00+00:00",
        "run_status": "partial",
        "next_update_due": "2026-11-23T09:00:00+00:00",
        "change_note": "Search lag is new.",
    }


def test_a_pasted_key_loses_its_spaces_and_line_break():
    seen = []
    with hub_replying(seen=seen, key="  hk_test\n") as hub:
        hub.page("open-incidents").push({"incidents": []}, data_as_of=AS_OF)
    (request,) = seen
    assert request.headers["Authorization"] == "Bearer hk_test"


def test_fail_sends_no_data():
    seen = []
    with hub_replying(seen=seen) as hub:
        hub.page("open-incidents").fail(change_note="The site was down.")
    assert json.loads(seen[0].content) == {
        "run_status": "failed",
        "change_note": "The site was down.",
    }


def test_times_keep_their_zone_and_strings_pass_through():
    seen = []
    with hub_replying(seen=seen) as hub:
        hub.page("open-incidents").push(
            [], data_as_of=datetime(2026, 11, 16, 10, tzinfo=timezone(timedelta(hours=1)))
        )
        hub.page("open-incidents").push([], data_as_of="2026-11-16T09:00:00Z")
    assert json.loads(seen[0].content)["data_as_of"] == "2026-11-16T10:00:00+01:00"
    assert json.loads(seen[1].content)["data_as_of"] == "2026-11-16T09:00:00Z"


def test_refuses_times_without_a_zone():
    with hub_replying() as hub, pytest.raises(ValueError, match="time zone"):
        hub.page("open-incidents").push({}, data_as_of=datetime(2026, 11, 16, 9))


def test_refuses_failed_as_a_push_status():
    with hub_replying() as hub, pytest.raises(ValueError, match=r"fail\(\)"):
        hub.page("open-incidents").push({}, data_as_of=AS_OF, run_status="failed")


def test_errors_carry_the_hubs_reasons():
    body = {"error": "the data doesn't match", "reasons": ["/n: want number, got string"]}
    with hub_replying(422, body) as hub, pytest.raises(HitokomaError) as err:
        hub.page("open-incidents").push({"n": "x"}, data_as_of=AS_OF)
    assert err.value.status == 422
    assert err.value.reasons == ["/n: want number, got string"]
    assert "want number" in str(err.value)


def test_errors_without_json_still_explain():
    def handle(_):
        return httpx.Response(502, text="Bad Gateway")

    hub = Hub("https://hub.example.com", key="k", transport=httpx.MockTransport(handle))
    with hub, pytest.raises(HitokomaError, match="Bad Gateway") as err:
        hub.page("open-incidents").fail()
    assert err.value.status == 502


@pytest.mark.parametrize(
    ("status", "content"),
    [(200, b"<html>not a hub</html>"), (503, b'["unexpected"]'), (500, b'"just a string"')],
)
def test_unexpected_answers_raise_hitokoma_error(status, content):
    def handle(_):
        return httpx.Response(status, content=content)

    hub = Hub("https://hub.example.com", key="k", transport=httpx.MockTransport(handle))
    with hub, pytest.raises(HitokomaError) as err:
        hub.page("open-incidents").fail()
    assert err.value.status == status


def test_unreachable_hub():
    def handle(request):
        raise httpx.ConnectError("refused", request=request)

    hub = Hub("https://hub.example.com", key="k", transport=httpx.MockTransport(handle))
    with hub, pytest.raises(HitokomaError, match="can't reach the hub") as err:
        hub.page("open-incidents").fail()
    assert err.value.status is None


MESSAGE = {
    "id": 7,
    "page": "open-incidents",
    "page_title": "Open incidents",
    "text": "which incident is oldest?",
    "sent_at": "2026-11-19T09:00:00Z",
    "history": [{"from": "agent", "text": "hello", "sent_at": "2026-11-19T08:00:00Z"}],
}


def test_messages_wait_and_reply():
    seen = []
    hub = hub_replying(body={"messages": [MESSAGE]}, seen=seen)
    msgs = hub.page("open-incidents").messages(wait=45)
    assert len(msgs) == 1
    m = msgs[0]
    assert (m.id, m.page, m.text, m.action) == (7, "open-incidents", MESSAGE["text"], None)
    assert m.page_title == "Open incidents"
    assert m.history[0]["from"] == "agent"
    request = seen[0]
    # A POST: collecting reserves what it returns, which a GET must never do.
    assert request.method == "POST"
    assert request.url.path == "/api/v1/pages/open-incidents/messages/collect"
    assert dict(request.url.params) == {"wait": "45"}
    # A wait longer than the client's 30 s must not time out on the way.
    assert request.extensions["timeout"]["read"] >= 60

    m.reply("INC-204")
    assert seen[1].method == "POST"
    assert seen[1].url.path == "/api/v1/messages/7/reply"
    assert json.loads(seen[1].content)["text"] == "INC-204"


def test_messages_for_a_button_and_waits_capped():
    seen = []
    hub_replying(body={"messages": []}, seen=seen).page("open-incidents").messages(
        action="acknowledge", wait=600
    )
    assert dict(seen[0].url.params) == {"wait": "50", "action": "acknowledge"}


def test_reply_refused_raises():
    seen = []
    hub = hub_replying(status=409, body={"error": "message 7: it was already answered"}, seen=seen)
    with pytest.raises(HitokomaError) as e:
        from hitokoma import Message

        Message(hub, MESSAGE).reply("again")
    assert e.value.status == 409
    assert "already answered" in str(e.value)
    assert len(seen) == 1  # a refusal isn't tried again


def test_listen_keeps_going_when_the_hub_is_unreachable(monkeypatch):
    calls = []

    def handle(request: httpx.Request) -> httpx.Response:
        calls.append(request)
        if len(calls) == 1:
            raise httpx.ConnectError("down")
        return httpx.Response(200, json={"messages": [MESSAGE]})

    monkeypatch.setattr("hitokoma._client.time.sleep", lambda s: None)
    hub = Hub("https://hub.example.com", key="hk_test", transport=httpx.MockTransport(handle))
    first = next(hub.page("open-incidents").listen())
    assert first.id == 7
    assert len(calls) == 2
    assert calls[1].url.params["limit"] == "1"  # one at a time, so none is held too long


def hub_answering(*answers, seen=None):
    """A Hub whose fake hub gives these answers in turn: (status, body), or an exception."""
    queue = list(answers)

    def handle(request: httpx.Request) -> httpx.Response:
        if seen is not None:
            seen.append(request)
        answer = queue.pop(0)
        if isinstance(answer, Exception):
            raise answer
        status, body = answer
        if isinstance(body, str):
            return httpx.Response(status, text=body)
        return httpx.Response(status, json=body)

    return Hub("https://hub.example.com", key="hk_test", transport=httpx.MockTransport(handle))


def test_listen_keeps_going_through_a_restart_behind_a_proxy(monkeypatch):
    monkeypatch.setattr("hitokoma._client.time.sleep", lambda s: None)
    seen = []
    hub = hub_answering(
        (502, "<html>Bad Gateway</html>"),
        (503, {"error": "starting"}),
        (200, {"messages": [MESSAGE]}),
        seen=seen,
    )
    assert next(hub.page("open-incidents").listen()).id == 7
    assert len(seen) == 3


@pytest.mark.parametrize("status", [401, 404])
def test_listen_stops_when_refused(monkeypatch, status):
    monkeypatch.setattr("hitokoma._client.time.sleep", lambda s: None)
    hub = hub_answering((status, {"error": "this hub doesn't know that key"}))
    with pytest.raises(HitokomaError) as e:
        next(hub.page("open-incidents").listen())
    assert e.value.status == status


def test_listen_for_a_button():
    seen = []
    hub = hub_answering((200, {"messages": [MESSAGE]}), seen=seen)
    next(hub.page("open-incidents").listen(action="acknowledge", wait=30))
    assert seen[0].url.path == "/api/v1/pages/open-incidents/messages/collect"
    assert dict(seen[0].url.params) == {"wait": "30", "action": "acknowledge", "limit": "1"}


def test_get_reads_the_page():
    seen = []
    page = {"name": "open-incidents", "revision": 3, "data": {"n": 57}}
    assert hub_replying(body=page, seen=seen).page("open-incidents").get() == page
    assert (seen[0].method, seen[0].url.path) == ("GET", "/api/v1/pages/open-incidents")


def test_reply_tries_again_after_a_server_error_with_the_same_key(monkeypatch):
    from hitokoma import Message

    monkeypatch.setattr("hitokoma._client.time.sleep", lambda s: None)
    seen = []
    hub = hub_answering((502, "<html>Bad Gateway</html>"), (201, {"id": 9}), seen=seen)
    Message(hub, MESSAGE).reply("INC-204")
    assert [r.url.path for r in seen] == ["/api/v1/messages/7/reply"] * 2
    first, second = (json.loads(r.content) for r in seen)
    assert first["text"] == second["text"] == "INC-204"
    # The hub gives a retry under the same key the reply it stored, so it never answers twice.
    assert first["key"] == second["key"]
    assert len(first["key"]) >= 16


def test_each_reply_has_a_key_of_its_own():
    from hitokoma import Message

    seen = []
    hub = hub_answering((201, {"id": 9}), (201, {"id": 10}), seen=seen)
    Message(hub, MESSAGE).reply("one")
    Message(hub, {**MESSAGE, "id": 8}).reply("two")
    assert json.loads(seen[0].content)["key"] != json.loads(seen[1].content)["key"]


def test_another_callers_reply_still_raises_after_a_retry(monkeypatch):
    from hitokoma import Message

    monkeypatch.setattr("hitokoma._client.time.sleep", lambda s: None)
    # The first try never reached the hub, and meanwhile someone else answered.
    hub = hub_answering(
        httpx.ConnectError("refused"),
        (409, {"error": "message 7: it was already answered, by another reply"}),
    )
    with pytest.raises(HitokomaError) as e:
        Message(hub, MESSAGE).reply("INC-204")
    assert e.value.status == 409


def test_reply_gives_up_after_two_tries(monkeypatch):
    from hitokoma import Message

    monkeypatch.setattr("hitokoma._client.time.sleep", lambda s: None)
    hub = hub_answering((503, {"error": "down"}), (503, {"error": "down"}))
    with pytest.raises(HitokomaError) as e:
        Message(hub, MESSAGE).reply("INC-204")
    assert e.value.status == 503


def test_reply_refused_is_not_tried_again():
    from hitokoma import Message

    seen = []
    hub = hub_answering((404, {"error": "message 7: no such message"}), seen=seen)
    with pytest.raises(HitokomaError):
        Message(hub, MESSAGE).reply("INC-204")
    assert len(seen) == 1


@pytest.mark.parametrize("wait", [0, 0.5, -1])
def test_listen_refuses_a_wait_under_a_second(wait):
    hub = hub_answering()  # no request is made
    with pytest.raises(ValueError):
        hub.page("open-incidents").listen(wait=wait)


def folder_with(tmp_path, **files):
    for name, text in files.items():
        (tmp_path / name).write_text(text + "\n")
    return tmp_path


def asked(hub):
    """Where a Hub sends its requests, and with which key."""
    return str(hub._client.base_url), hub._client.headers["Authorization"]


@pytest.fixture
def no_settings(monkeypatch, tmp_path):
    for name in ("HITOKOMA_URL", "HITOKOMA_KEY"):
        monkeypatch.delenv(name, raising=False)
    monkeypatch.setenv("HITOKOMA_DATA_DIR", str(tmp_path))
    return tmp_path


def test_hub_with_no_arguments_is_the_hub_on_this_machine(no_settings):
    folder_with(no_settings, url="http://127.0.0.1:8080", key="hk_local")
    assert asked(Hub()) == ("http://127.0.0.1:8080", "Bearer hk_local")
    # A key given outright, with no address, goes to the same hub.
    assert asked(Hub(key="hk_other")) == ("http://127.0.0.1:8080", "Bearer hk_other")


def test_a_key_goes_only_to_the_hub_it_was_given_for(no_settings, monkeypatch):
    folder_with(no_settings, url="http://127.0.0.1:8080", key="hk_local")
    # An address passed to Hub() never gets the local key...
    with pytest.raises(HitokomaError, match="give the key for https://elsewhere"):
        Hub("https://elsewhere.example")
    # ...nor a key set for another hub in the environment.
    monkeypatch.setenv("HITOKOMA_URL", "https://hub-a.example")
    monkeypatch.setenv("HITOKOMA_KEY", "hk_for_hub_a")
    with pytest.raises(HitokomaError, match="give the key for https://hub-b"):
        Hub("https://hub-b.example")
    assert asked(Hub()) == ("https://hub-a.example", "Bearer hk_for_hub_a")
    assert asked(Hub("https://hub-b.example", key="hk_for_hub_b")) == (
        "https://hub-b.example",
        "Bearer hk_for_hub_b",
    )
    # The two settings go together: one alone names no hub, and the local key isn't
    # sent to an address from the environment.
    monkeypatch.delenv("HITOKOMA_KEY")
    with pytest.raises(HitokomaError, match="HITOKOMA_URL and HITOKOMA_KEY together"):
        Hub()
    monkeypatch.delenv("HITOKOMA_URL")
    monkeypatch.setenv("HITOKOMA_KEY", "hk_for_hub_a")
    with pytest.raises(HitokomaError, match="HITOKOMA_URL and HITOKOMA_KEY together"):
        Hub()


def test_the_local_hub_is_reached_directly_never_through_a_proxy(no_settings, monkeypatch):
    folder_with(no_settings, url="http://127.0.0.1:8080", key="hk_local")
    monkeypatch.setenv("HTTP_PROXY", "http://proxy.example:3128")
    monkeypatch.setenv("ALL_PROXY", "http://proxy.example:3128")
    assert Hub()._client.trust_env is False
    # A hub elsewhere uses the environment's proxy like any other request.
    assert Hub("https://hub.example", key="hk_x")._client.trust_env is True


def test_a_request_goes_to_the_hub_and_nowhere_else():
    seen = []
    hub = hub_replying(seen=seen)
    for path in (
        "https://elsewhere.example/steal",
        "//elsewhere.example/steal",
        "api/v1/pages",
        "http://127.0.0.1:9/x",
    ):
        with pytest.raises(HitokomaError, match="isn't a path on the hub"):
            hub.request("GET", path)
    assert seen == []
    hub.request("GET", "/api/v1/pages", params={"next": "https://x.example/"})
    assert (
        str(seen[0].url) == "https://hub.example.com/api/v1/pages?next=https%3A%2F%2Fx.example%2F"
    )


def test_hub_with_no_arguments_says_what_is_missing(no_settings):
    with pytest.raises(HitokomaError, match="no hub has run on this machine"):
        Hub()
    folder_with(no_settings, url="http://127.0.0.1:8080")
    with pytest.raises(HitokomaError, match="hitokoma key"):
        Hub()


def test_request_reaches_any_route():
    seen = []
    hub = hub_replying(status=201, body={"page_url": "https://hub.example.com/p/x"}, seen=seen)
    assert hub.request("POST", "/api/v1/pages", json={"title": "X"})["page_url"].endswith("/p/x")
    assert (seen[0].method, seen[0].url.path) == ("POST", "/api/v1/pages")
    assert json.loads(seen[0].content) == {"title": "X"}
