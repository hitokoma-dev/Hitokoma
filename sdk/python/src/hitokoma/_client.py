from __future__ import annotations

import dataclasses
import os
import secrets
import time
from collections.abc import Iterator, Mapping
from datetime import date, datetime
from pathlib import Path
from typing import Any, Literal

import httpx

_VERSION = "0.1.0"


class HitokomaError(Exception):
    """The hub refused a request, or couldn't be reached.

    ``status`` is the HTTP status (None if the hub couldn't be reached). ``reasons``
    lists why data didn't match the page's data shape, for a 422.
    """

    def __init__(
        self, message: str, *, status: int | None = None, reasons: list[str] | None = None
    ):
        super().__init__(message)
        self.message = message
        self.status = status
        self.reasons = reasons or []

    def __str__(self) -> str:
        if not self.reasons:
            return self.message
        return self.message + "".join(f"\n  - {r}" for r in self.reasons)


def _local_hub() -> tuple[str | None, str | None]:
    """The hub on this machine, as its data folder says: where it listens, and its key."""
    folder = Path(os.environ.get("HITOKOMA_DATA_DIR") or Path.home() / ".hitokoma")

    def read(name: str) -> str | None:
        try:
            return (folder / name).read_text().strip() or None
        except OSError:
            return None

    return read("url"), read("key")


def _find(url: str | None, key: str | None) -> tuple[str, str, bool]:
    """Settles which hub to talk to and with which key, as a pair, and whether it is the
    hub on this machine.

    A key is only ever sent to the hub it was given for:

    - an address passed to Hub() needs its key passed with it;
    - HITOKOMA_URL and HITOKOMA_KEY are used together, or not at all;
    - with neither, the hub on this machine and the key in its data folder.
    """
    if url:
        if not key:
            raise HitokomaError(
                f"give the key for {url}: Hub(url, key=...). A key from HITOKOMA_KEY or kept "
                "on this machine is for another hub, and is never sent to an address it "
                "wasn't given for."
            )
        return url, key, False
    env_url = os.environ.get("HITOKOMA_URL") or None
    env_key = os.environ.get("HITOKOMA_KEY") or None
    if env_url or env_key:
        if not (env_url and (key or env_key)):
            raise HitokomaError(
                "set HITOKOMA_URL and HITOKOMA_KEY together, for a hub elsewhere; with "
                "neither set, Hub() is the hub on this machine."
            )
        return env_url, key or env_key, False
    here, kept = _local_hub()
    if not here:
        raise HitokomaError(
            "no hub has run on this machine: start one with `hitokoma`, or name a hub "
            "with Hub(url, key=...) or HITOKOMA_URL and HITOKOMA_KEY."
        )
    if not (key or kept):
        raise HitokomaError(
            "this machine's hub keeps no key file: run `hitokoma key` once, or pass key=..."
        )
    return here, key or kept, True


class Hub:
    """A connection to a Hitokoma hub with its key.

    ``Hub()`` with no arguments is the hub running on this machine: its address and key
    come from its data folder (``~/.hitokoma``, or ``HITOKOMA_DATA_DIR``), so there is
    nothing to configure. For a hub elsewhere, pass its address and its key, or set
    ``HITOKOMA_URL`` and ``HITOKOMA_KEY``.

    Use it as a context manager, or call ``close()`` when done. Spaces and line breaks
    around the key are dropped, so a key pasted with its line still works.
    """

    def __init__(
        self,
        url: str | None = None,
        key: str | None = None,
        *,
        timeout: float = 30.0,
        transport: httpx.BaseTransport | None = None,
    ):
        url, key, local = _find(url, key)
        self._timeout = timeout
        self._client = httpx.Client(
            base_url=url.rstrip("/"),
            headers={
                "Authorization": f"Bearer {key.strip()}",
                "User-Agent": f"hitokoma-python/{_VERSION}",
            },
            timeout=timeout,
            transport=transport,
            # The hub on this machine is reached directly: a proxy named in the
            # environment (HTTP_PROXY) would otherwise be handed its key.
            trust_env=not local,
        )

    def page(self, name: str) -> Page:
        """The page with this name, such as ``"open-incidents"``."""
        return Page(self, name)

    def close(self) -> None:
        self._client.close()

    def __enter__(self) -> Hub:
        return self

    def __exit__(self, *exc: object) -> None:
        self.close()

    def request(
        self,
        method: str,
        path: str,
        *,
        json: dict[str, Any] | None = None,
        params: dict[str, Any] | None = None,
        timeout: float | None = None,
    ) -> dict[str, Any]:
        """Any route of the hub's API, for what this package has no method for, such as
        making a page: ``hub.request("POST", "/api/v1/pages", json={...})``. Returns the
        answer's JSON; raises HitokomaError with the hub's words when it refuses.

        ``path`` is a path on the hub, starting with one slash. A whole address is
        refused: the request carries the hub's key, which goes to the hub and nowhere else.
        """
        return self._request(method, path, json=json, params=params, timeout=timeout)

    def _request(
        self,
        method: str,
        path: str,
        *,
        json: dict[str, Any] | None = None,
        params: dict[str, Any] | None = None,
        timeout: float | None = None,
    ) -> dict[str, Any]:
        if not path.startswith("/") or path.startswith("//") or "://" in path.split("?")[0]:
            raise HitokomaError(
                f"{path!r} isn't a path on the hub: start it with one slash, like /api/v1/pages"
            )
        try:
            response = self._client.request(
                method, path, json=json, params=params, timeout=timeout or self._timeout
            )
        except httpx.HTTPError as e:
            raise HitokomaError(f"can't reach the hub: {e}") from e
        try:
            payload = response.json()
        except ValueError:
            payload = None
        if not isinstance(payload, dict):
            payload = None
        if response.is_success:
            if payload is None:
                raise HitokomaError(
                    "the hub's answer isn't JSON; is the URL a Hitokoma hub?",
                    status=response.status_code,
                )
            return payload
        payload = payload or {}
        message = payload.get("error") or response.text.strip() or f"HTTP {response.status_code}"
        reasons = payload.get("reasons")
        if not isinstance(reasons, list):
            reasons = None
        raise HitokomaError(message, status=response.status_code, reasons=reasons)


class Page:
    """One page on the hub, by its name."""

    def __init__(self, hub: Hub, name: str):
        self._hub = hub
        self.name = name

    def push(
        self,
        data: Any,
        *,
        data_as_of: datetime | str,
        run_status: Literal["complete", "partial"] = "complete",
        next_update_due: datetime | str | None = None,
        change_note: str | None = None,
    ) -> dict[str, Any]:
        """Send this run's data. It must match the page's data shape.

        ``data`` may be dicts, lists and plain values, Pydantic models or dataclasses.
        ``data_as_of`` is when the data was true, with a time zone. Use
        ``run_status="partial"`` when only part of the data is there; the page shows a
        warning. Raises HitokomaError if the hub refuses it; the page then keeps its last
        good data.
        """
        if run_status not in ("complete", "partial"):
            raise ValueError(
                'run_status must be "complete" or "partial"; use fail() for a failed run'
            )
        body: dict[str, Any] = {
            "data": _jsonable(data),
            "data_as_of": _time(data_as_of, "data_as_of"),
            "run_status": run_status,
        }
        return self._send(body, next_update_due, change_note)

    def fail(
        self,
        *,
        change_note: str | None = None,
        next_update_due: datetime | str | None = None,
    ) -> dict[str, Any]:
        """Report a run that produced nothing usable. The page keeps its last good data,
        and says that the last run failed."""
        return self._send({"run_status": "failed"}, next_update_due, change_note)

    def _send(
        self, body: dict[str, Any], next_update_due: datetime | str | None, change_note: str | None
    ) -> dict[str, Any]:
        if next_update_due is not None:
            body["next_update_due"] = _time(next_update_due, "next_update_due")
        if change_note:
            body["change_note"] = change_note
        return self._hub._request("PUT", f"/api/v1/pages/{self.name}/data", json=body)

    def messages(
        self, *, wait: float = 0, action: str | None = None, limit: int | None = None
    ) -> list[Message]:
        """The owner's messages waiting for an answer on this page, oldest first.

        Chat messages by default; ``action="acknowledge"`` gives the answers from that
        button instead. ``wait`` waits up to that many seconds (at most 50) for one to
        arrive. Each message is yours alone for two minutes: answer it with
        ``reply()``, or it's handed out again. So a message can reach you twice: what
        you do with a button's answer must be safe to do again.
        """
        params: dict[str, Any] = {"wait": int(min(max(wait, 0), 50))}
        if action is not None:
            params["action"] = action
        if limit is not None:
            params["limit"] = limit
        # A POST: collecting reserves what it returns.
        body = self._hub._request(
            "POST",
            f"/api/v1/pages/{self.name}/messages/collect",
            params=params,
            timeout=params["wait"] + 15,
        )
        return [Message(self._hub, m) for m in body.get("messages", [])]

    def get(self) -> dict[str, Any]:
        """The page as it stands: its ``title``, ``revision``, ``data``, ``shows_sample``,
        ``data_schema``, ``sample_data`` and ``source``. Until the first data arrives,
        ``shows_sample`` is true, ``data`` is missing and the owner sees ``sample_data``.
        An answer loop hands its model what the owner sees, saying when it's the sample.
        """
        return self._hub._request("GET", f"/api/v1/pages/{self.name}")

    def listen(self, *, wait: float = 45, action: str | None = None) -> Iterator[Message]:
        """The owner's chat messages on this page as they arrive, for good: the loop of an
        agent that answers while it runs. The page shows it as online. ``action`` gives
        that button's answers instead; listening for those doesn't show it online. If
        the hub can't be reached, or answers with a server error while it restarts, it
        tries again every few seconds.

            for msg in page.listen():
                msg.reply(answer(msg.text, msg.history))
        """
        # A listener waits at least a second on each ask: one that doesn't would ask the
        # hub over and over with no pause, and the page wouldn't show it online. Checked
        # here, before the loop starts, so a wrong wait fails where it was written.
        if wait < 1:
            raise ValueError("listen() needs wait of at least 1 second; use messages() to ask once")
        return self._listen(wait, action)

    def _listen(self, wait: float, action: str | None) -> Iterator[Message]:
        while True:
            try:
                # One at a time: each is yours for two minutes, so a slow answer never
                # lets a message you're holding go to someone else.
                batch = self.messages(wait=wait, action=action, limit=1)
            except HitokomaError as e:
                # A refusal (a replaced key, a deleted page) ends the loop. A hub that
                # can't be reached, or a proxy's 502 while it restarts, doesn't.
                if not _passing(e):
                    raise
                time.sleep(5)
                continue
            yield from batch


class Message:
    """A message from a page's owner: typed in the chat beside the page, or sent by a
    button on it.

    ``text`` is what the hub's owner typed: a question about the page, or a change they
    want to it. For a button, ``action`` is the button's and ``item`` is a value from the
    page's data: look it up among your own ids before acting on it. ``page`` is the
    page's name. ``history`` is the conversation before a typed message, oldest first,
    each a dict with ``id``, ``from`` ("owner" or "agent"), ``text``, ``action``,
    ``item``, ``reply_to`` (on a reply: the id of the message it answers) and
    ``sent_at``; a button's answer has none.
    """

    def __init__(self, hub: Hub, fields: dict[str, Any]):
        self._hub = hub
        self.id: int = fields["id"]
        self.page: str = fields["page"]
        self.page_title: str = fields.get("page_title", "")
        self.text: str = fields["text"]
        self.action: str | None = fields.get("action") or None
        self.item: str | None = fields.get("item") or None
        self.sent_at: str = fields["sent_at"]
        self.history: list[dict[str, Any]] = fields.get("history") or []

    def reply(self, text: str) -> None:
        """Answer the owner. They see it in the chat beside the page.

        If the hub can't be reached or answers with a server error, it tries once more a
        few seconds later, with the same key, so a reply whose answer was lost on the way
        back is never stored twice. Raises HitokomaError with status 409 if the message
        was already answered by another reply.
        """
        path = f"/api/v1/messages/{self.id}/reply"
        body = {"text": text, "key": secrets.token_urlsafe(16)}
        try:
            self._hub._request("POST", path, json=body)
            return
        except HitokomaError as e:
            if not _passing(e):
                raise
        time.sleep(3)
        self._hub._request("POST", path, json=body)

    def __repr__(self) -> str:
        return f"Message(id={self.id}, page={self.page!r}, text={self.text!r})"


def _passing(e: HitokomaError) -> bool:
    """Whether a failure may pass on its own: the hub couldn't be reached, or it (or a
    proxy in front of it) answered with a server error, as during a restart."""
    return e.status is None or e.status >= 500


def _time(value: datetime | str, name: str) -> str:
    if isinstance(value, str):
        return value
    if not isinstance(value, datetime):
        raise TypeError(f"{name} must be a datetime or an RFC 3339 string")
    if value.tzinfo is None or value.utcoffset() is None:
        raise ValueError(f"{name} needs a time zone, such as datetime.now(UTC)")
    return value.isoformat()


def _jsonable(value: Any) -> Any:
    """Turns Pydantic models, dataclasses, dates and containers of them into JSON values."""
    if hasattr(value, "model_dump"):
        return value.model_dump(mode="json")
    if dataclasses.is_dataclass(value) and not isinstance(value, type):
        return _jsonable(dataclasses.asdict(value))
    if isinstance(value, Mapping):
        return {str(k): _jsonable(v) for k, v in value.items()}
    if isinstance(value, list | tuple):
        return [_jsonable(v) for v in value]
    if isinstance(value, datetime | date):
        return value.isoformat()
    return value
