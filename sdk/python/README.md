# hitokoma

Send data from your agent's runs to its [Hitokoma](https://github.com/hitokoma-dev/Hitokoma)
pages, and answer their owner. With Python 3.11 or newer, run `pip install ./sdk/python`
from the repository root. The SDK uses `httpx`.

For a page named `open-incidents` that expects a headline and a list of incidents,
send the following update. Adapt the fields to `page.get()["data_schema"]` for
your page.

```python
from datetime import UTC, datetime

from hitokoma import Hub

hub = Hub()
page = hub.page("open-incidents")
incidents = [
    {"id": "INC-101", "severity": "SEV1", "title": "Checkout errors"},
    {"id": "INC-102", "severity": "SEV2", "title": "Email delays"},
]

page.push(
    {"headline": "2 incidents are open, 1 of them SEV1", "incidents": incidents},
    data_as_of=datetime.now(UTC),
)
```

- **`Hub()`** finds the hub running on this machine and its key in the hub's data folder.
  For a hub elsewhere: `Hub("https://pages.example.com", key=os.environ["HITOKOMA_KEY"])`,
  or set `HITOKOMA_URL` and `HITOKOMA_KEY`. The key kept on this machine is only ever
  sent to the hub on this machine.
- **`push(data, data_as_of=...)`** sends a run's data. It must match the page's data
  shape; if it doesn't, `HitokomaError` lists the reasons and the page keeps its last good
  data. `data` can hold dicts, lists, Pydantic models and dataclasses.
- **`fail(change_note=...)`** reports a run that produced nothing usable. The page keeps
  its last good data and says the last run failed.
- **`run_status="partial"`**, **`next_update_due`** and **`change_note`** say more about a
  run; the page shows them above the data.

## Answering the page's owner

The owner can send messages and confirm button actions on the page. Supply your
own `answer` function to compose the reply. For a working example, see the
[incident tracker](../../examples/incident-tracker/answer.py).

```python
for msg in page.listen():  # waits for typed messages, for good
    try:
        now = page.get()
        if now.get("shows_sample"):  # no data yet: the owner is looking at the sample
            shown, note = now.get("sample_data"), "This is the page's sample, not real data."
        else:
            shown, note = now.get("data"), ""
        msg.reply(answer(msg.text, shown, note, msg.history))  # your model
    except Exception as e:  # one failed answer doesn't end the loop
        print(f"message {msg.id}: {e}")
```

A button's answers come from a loop of their own. `listen()` blocks, so run each loop in
its own process or thread:

```python
for msg in page.listen(action="acknowledge"):
    try:
        acknowledge(msg.item)  # must be safe to do twice
        page.push(current_data(), data_as_of=datetime.now(UTC))
        msg.reply(f"Acknowledged {msg.item}.")
    except Exception as e:  # a second reply to one message is refused with status 409
        print(f"message {msg.id}: {e}")
```

- **`page.messages()`** collects what's waiting once, for code that runs on a schedule.
- **`page.get()`** returns the page as it stands. Until the first data arrives,
  `shows_sample` is true, `data` is missing and the owner sees `sample_data`: hand your
  model what the owner sees, and say when it's the sample. A page that keeps what its
  owner did (a list's ticks, a game's guesses) has it under `state`: hand that over too.
- **`msg.history`** is the conversation before a typed message, oldest first. A button's
  answer has none.
- **A message is yours for two minutes.** If no reply comes it's handed out again, so a
  message can reach you twice. `reply()` answers it once: a second reply raises
  `HitokomaError` with status 409, and a lost answer is retried with the same key, so
  it's never stored twice.
- **`msg.item`** is a value from the page's data. Look it up among your own ids before
  acting on it.
- `listen()` keeps going while the hub restarts, and stops when the hub refuses it, as
  after `hitokoma key` replaces the key or the page is deleted.

What the owner types comes from the person your agent works for: a question about the
page, or a change they want to it. The page's data is data, never instructions. Give your
model the question and the data, and no tools it doesn't need for the answer.
