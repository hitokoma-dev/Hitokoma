"""The example end to end, against a real hub: the page, a run, a button, a question, and
a model writing the page through `hitokoma mcp`."""

import json

import pytest
from hitokoma import Hub

import answer
import demo
import run
import write_ready_page


def test_the_page_a_run_a_button_and_a_question(hub, capsys):
    write_ready_page.main()
    out = capsys.readouterr().out
    assert f"{hub}/p/incident-tracker" in out
    assert "Warning" not in out  # the hub has nothing to say about the page

    with Hub() as h:  # this machine's hub, found by its data folder
        page = h.page(demo.PAGE)
        run.send(page, None)
        shown = page.get()["data"]
        assert [i["id"] for i in shown["incidents"]] == [
            "INC-2035",
            "INC-2038",
            "INC-2040",
            "INC-2041",
        ]
        assert not any(i.get("acknowledged") for i in shown["incidents"])
        assert shown["by_day"][-1]["open"] == len(shown["incidents"])

        # Nothing waits, so both loops have nothing to do.
        assert page.messages() == []
        assert page.messages(action="acknowledge") == []
        assert list(answer.waiting(page)) == []


def test_a_model_writes_the_page_through_hitokoma_mcp(hub):
    pytest.importorskip("pydantic_ai")
    from pydantic_ai.messages import ModelResponse, TextPart, ToolCallPart
    from pydantic_ai.models.function import FunctionModel

    import write_page

    seen = {"tools": None, "guide": None}

    def model(messages, info):
        """Stands in for a model: reads the guide for its style, then sends the ready page."""
        seen["tools"] = sorted(t.name for t in info.function_tools)
        returns = [
            p
            for m in messages
            for p in getattr(m, "parts", [])
            if getattr(p, "part_kind", "") == "tool-return"
        ]
        if not returns:
            return ModelResponse(parts=[ToolCallPart("page_guide", {"style": "monitor"})])
        if returns[-1].tool_name == "page_guide":
            seen["guide"] = str(returns[-1].content)
            return ModelResponse(
                parts=[
                    ToolCallPart(
                        "create_page",
                        {
                            "name": demo.PAGE,
                            "agent": demo.AGENT,
                            "title": "Open incidents",
                            "style": "monitor",
                            "source": (demo.HERE / "page.tsx").read_text(),
                            "data_schema": json.loads((demo.HERE / "schema.json").read_text()),
                            "sample_data": demo.sample_data(),
                        },
                    )
                ]
            )
        return ModelResponse(parts=[TextPart("Done.")])

    link = write_page.write(FunctionModel(model))
    assert link == f"{hub}/p/incident-tracker"
    # The model was offered the hub's tools, and read the guide it asked for.
    assert {"page_guide", "create_page", "update_page", "push_data"} <= set(seen["tools"])
    assert "## Style: monitor" in seen["guide"]
    with Hub() as h:
        made = h.page(demo.PAGE).get()
        assert made["title"] == "Open incidents" and made["shows_sample"] is True
    assert "exactly this data_schema" in write_page.request()


def test_the_next_command_names_a_page_that_isnt_the_usual_one(monkeypatch):
    monkeypatch.setattr(demo, "PAGE", demo.AGENT)
    assert demo.command("run.py") == "uv run run.py"
    monkeypatch.setattr(demo, "PAGE", "tracked-incidents")
    assert demo.command("run.py") == "HITOKOMA_PAGE=tracked-incidents uv run run.py"
