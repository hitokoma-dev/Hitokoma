# The incident tracker

An agent that keeps a page of open incidents up to date, answers its owner's questions
about the page, and acts on the page's Acknowledge buttons. The incidents are stand-ins
(`tickets.py`); put your own system in their place.

Start the hub (`hitokoma`), then in this folder:

```sh
uv run write_ready_page.py   # makes the page, with no model
uv run run.py                # one run: sends the incidents, handles Acknowledge presses
uv run answer.py             # answers the chat beside the page, from a few rules
```

Open the link the first command prints. Nothing is configured: the scripts find the hub
on this machine and its key by themselves. For a hub elsewhere, set `HITOKOMA_URL` and
`HITOKOMA_KEY`.

`uv run run.py --every 15` keeps sending every 15 minutes; `uv run answer.py --once`
answers what's waiting and stops, for code that runs on a schedule.

## With a model

```sh
export MODEL=anthropic:claude-sonnet-5-5   # as pydantic-ai names it, with its provider's key
uv run --group pydantic-ai write_page.py   # the model writes the page
uv run --group pydantic-ai answer.py       # the model answers the chat
```

`write_page.py` gives the model the hub's tools through `hitokoma mcp`, as an assistant
gets them. `answer.py` gives the model the page's data and the question, and no tools: it
can only write an answer.

## What's where

| File | Shows |
|---|---|
| `page.tsx`, `schema.json` | The page and the shape of its data |
| `write_ready_page.py` | Making a page with one request |
| `write_page.py` | A model making it, with pydantic-ai |
| `run.py` | Sending data on each run, and handling a button's answers |
| `answer.py` | Answering the owner, with rules or with a model |
| `tickets.py` | The stand-in for your ticket system |

Until the `hitokoma` Python package is on PyPI it's installed from this repository
(`sdk/python`), so run the example from a checkout. `uv run --group dev pytest` runs its
tests; the ones that need a hub use `bin/hitokoma` (`make build`).
