"""The answer loop: what it tells the model, what it answers with no model, and that one
failed answer doesn't end it."""

from hitokoma import HitokomaError

import answer

DATA = {
    "headline": "2 incidents are open",
    "incidents": [
        {"id": "INC-2035", "title": "Search lag", "severity": "SEV3", "open_minutes": 1440},
        {
            "id": "INC-2041",
            "title": "Checkout errors",
            "severity": "SEV1",
            "open_minutes": 42,
            "acknowledged": True,
        },
    ],
}


class Msg:
    def __init__(self, text, history=(), id=7):
        self.id, self.text, self.history, self.replies = id, text, list(history), []

    def reply(self, text):
        self.replies.append(text)


class Page:
    def __init__(self, data=DATA):
        self.data = data

    def get(self):
        return {"data": self.data} if self.data is not None else {}


def test_answers_from_the_pages_data_with_no_model():
    assert (
        answer.by_rules(Msg("Which is the oldest?"), DATA)
        == "INC-2035 (Search lag) has been open longest: 1 day."
    )
    assert (
        answer.by_rules(Msg("which aren't acknowledged"), DATA) == "Not acknowledged yet: INC-2035."
    )
    assert answer.by_rules(Msg("Any SEV1?"), DATA) == "SEV1 now: INC-2041 (Checkout errors)."
    assert "2 incidents are open" in answer.by_rules(Msg("hello"), DATA)
    assert "no data yet" in answer.by_rules(Msg("hello"), None)


def test_a_question_about_the_sample_is_answered_from_the_sample(monkeypatch):
    monkeypatch.setattr(answer, "MODEL", "")
    # The owner sees the sample until the first run, and asks about what they see.
    page = Page()
    page.get = lambda: {"shows_sample": True, "sample_data": DATA}
    msg = Msg("Which has been open longest?")
    answer.answer(page, msg)
    assert "INC-2035" in msg.replies[0]
    assert "sample" in msg.replies[0]
    prompt = answer.prompt(msg, DATA, sample=True)
    assert "sample data, not real incidents" in prompt
    assert '"INC-2035"' in prompt


def test_the_prompt_tells_a_button_press_from_the_owners_words():
    history = [
        {"from": "owner", "text": "Is checkout still down?"},
        {"from": "agent", "text": "Yes, for 42 minutes."},
        {
            "from": "owner",
            "text": "acknowledge INC-2041",
            "action": "acknowledge",
            "item": "INC-2041",
        },
    ]
    prompt = answer.prompt(Msg("And now?", history), DATA)
    assert "Owner: Is checkout still down?" in prompt
    assert "You: Yes, for 42 minutes." in prompt
    assert "pressed the page's button: acknowledge INC-2041" in prompt
    assert "Owner: acknowledge INC-2041" not in prompt
    assert prompt.rstrip().endswith("The owner asks: And now?")
    assert '"INC-2035"' in prompt  # the page's data, as the model's only source


def test_one_failed_answer_does_not_end_the_loop(monkeypatch, capsys):
    monkeypatch.setattr(answer, "MODEL", "")
    # The page can't be read: the owner still gets a reply, and nothing is raised.
    broken = Page()
    broken.get = lambda: (_ for _ in ()).throw(HitokomaError("the hub is restarting", status=502))
    msg = Msg("Which is oldest?")
    answer.answer(broken, msg)
    assert msg.replies == ["Sorry, I couldn't answer that just now. Please ask again."]

    # Another loop answered first: that's no failure either.
    late = Msg("Which is oldest?")
    late.reply = lambda text: (_ for _ in ()).throw(HitokomaError("already answered", status=409))
    answer.answer(Page(), late)
    assert "Message 7" not in capsys.readouterr().err.split("no answer")[-1]

    fine = Msg("Which is oldest?", id=8)
    answer.answer(Page(), fine)
    assert "INC-2035" in fine.replies[0]
