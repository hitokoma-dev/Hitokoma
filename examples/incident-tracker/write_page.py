"""Have a model write the incident page, with pydantic-ai.

    MODEL=anthropic:claude-sonnet-5-5 uv run --group pydantic-ai write_page.py

The model gets the hub's tools the way any assistant does, through `hitokoma mcp`, which
finds the hub on this machine and its key by itself: there is nothing to configure but the
model. It reads the guide for the style it picks, writes the page, and fixes it if the
hub refuses it. write_ready_page.py makes the same page with no model.

MODEL is a model as pydantic-ai names it; its provider's own key goes in the usual
variable, such as ANTHROPIC_API_KEY.
"""

import json
import os
import shutil
import sys

os.environ.setdefault("PYDANTIC_AI_NO_BANNER", "1")

import demo

# Enough turns to read the guide, write the page and fix it a few times. A model that
# goes round in circles stops here and not at the end of your budget.
MAX_TURNS = 12

INSTRUCTIONS = """\
You write pages on a Hitokoma hub, through its tools. Read page_guide for the style that
fits the page's job before you write, and follow it. When the hub refuses a page, fix
what it says and send it again. Finish with the page's page_url, exactly as the hub
returned it.
"""


def request() -> str:
    """What the model is asked for. The data's shape is the example's own, since run.py
    sends data in it."""
    schema = (demo.HERE / "schema.json").read_text()
    sample = json.dumps(demo.sample_data(), indent=2)
    return (
        f'Make a page named "{demo.PAGE}" for the agent "{demo.AGENT}", titled "Open '
        'incidents": the incidents open now, the SEV1 ones in a section of their own above '
        "the rest. Above the list: how many opened and how many were resolved in the last 14 "
        "days, a chart of how many were open day by day, how the open ones split by severity, "
        "and how many are acknowledged. Each incident links to its ticket and has a button "
        'that acknowledges it (action "acknowledge", about the incident\'s id), or says it '
        "was acknowledged.\n\n"
        f"Use exactly this data_schema:\n{schema}\n\nand this sample_data:\n{sample}"
    )


def hitokoma() -> str:
    """The hitokoma program: HITOKOMA_BIN, or the one on PATH."""
    found = os.environ.get("HITOKOMA_BIN") or shutil.which("hitokoma")
    if not found:
        sys.exit("Can't find the hitokoma program: put it on PATH, or set HITOKOMA_BIN.")
    return found


def write(model) -> str | None:
    """Runs the model with the hub's tools and returns the link of the page it made."""
    from fastmcp.client.transports import StdioTransport
    from pydantic_ai import Agent, UsageLimits
    from pydantic_ai.mcp import MCPToolset
    from pydantic_ai.messages import ModelRequest, ToolReturnPart

    remote, key = os.environ.get("HITOKOMA_URL"), os.environ.get("HITOKOMA_KEY")
    if remote or key:
        # A hub elsewhere, the one the other scripts use with these two settings: its
        # /mcp address, with its key.
        if not (remote and key):
            sys.exit("Set HITOKOMA_URL and HITOKOMA_KEY together, for a hub elsewhere.")
        hub = MCPToolset(
            f"{remote.rstrip('/')}/mcp", headers={"Authorization": f"Bearer {key}"}, max_retries=3
        )
    else:
        # The hub on this machine, through `hitokoma mcp`. A program started for MCP
        # doesn't get this one's environment, so a data folder that isn't the usual one is
        # named outright.
        args = ["mcp"]
        if os.environ.get("HITOKOMA_DATA_DIR"):
            args += ["-data-dir", os.environ["HITOKOMA_DATA_DIR"]]
        hub = MCPToolset(StdioTransport(command=hitokoma(), args=args), max_retries=3)
    agent = Agent(model, toolsets=[hub], instructions=INSTRUCTIONS)
    result = agent.run_sync(request(), usage_limits=UsageLimits(request_limit=MAX_TURNS))
    # The link comes from the hub's own answer, never from the model's account of it.
    link = None
    for message in result.all_messages():
        if not isinstance(message, ModelRequest):
            continue
        for part in message.parts:
            if isinstance(part, ToolReturnPart) and part.tool_name in (
                "create_page",
                "update_page",
            ):
                answer = part.content
                if isinstance(answer, str):
                    try:
                        answer = json.loads(answer)
                    except ValueError:
                        continue
                if isinstance(answer, dict) and answer.get("page_url"):
                    link = answer["page_url"]
    return link


def main() -> None:
    model = os.environ.get("MODEL", "").strip()
    if not model:
        sys.exit(
            "Set MODEL to a model as pydantic-ai names it, such as anthropic:claude-sonnet-5-5, "
            "with its provider's key. For the same page with no model: uv run write_ready_page.py"
        )
    link = write(model)
    if not link:
        sys.exit("The model finished without making the page. Run it again, or try another model.")
    print(f"The page is live: {link}")
    print(f"It shows its sample. Send it data with: {demo.command('run.py')}")


if __name__ == "__main__":
    main()
