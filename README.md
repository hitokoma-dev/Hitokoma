<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="internal/ui/static/logo-dark.svg">
    <img src="internal/ui/static/logo.svg" alt="Hitokoma" width="560">
  </picture>
</h1>

<p align="center">
  <b>A self-hosted home for the pages your agents build.</b>
  <br>
  <a href="https://hitokoma.dev/">Website</a> ·
  <a href="https://hitokoma.dev/#how">Watch the one-minute demo</a> ·
  <a href="https://github.com/hitokoma-dev/Hitokoma/releases">Releases</a>
</p>

Ask your assistant for a report, a dashboard, a small app or a website. It publishes
the page to your own hub, where you can share it read-only and ask the agent about it.
Your code can keep its data fresh after the chat ends.

[![Watch the demo. The deploy log shows a checkout rollback on Friday and the version it replaced.](docs/img/demo.webp)](https://hitokoma.dev/#how)

Hitokoma runs as one binary on your machine. Claude Code, Codex and other MCP clients
connect to it, and [the Hitokoma skill](#the-skill) teaches them to make pages. Without
MCP, use the HTTP API or the [Python SDK](sdk/python). The hub stores pages, data and
conversations locally, and you decide which agents can reach them. A page is code
written by AI, so it runs in a sealed frame that can't send requests of its own.

[Try the incident tracker](#try-the-incident-tracker) with no model or API subscription.

<table>
<tr>
<td width="50%"><a href="docs/img/incidents-dark.webp"><img src="docs/img/incidents-dark.webp" alt="The incident tracker in dark mode: four open incidents, one of them SEV1, with sparklines of incidents opened and resolved, a chart of those open at the end of each day over two weeks, and a breakdown by severity."></a><br>Open incidents over two weeks · the example in this repo</td>
<td width="50%"><a href="docs/img/decision.webp"><img src="docs/img/decision.webp" alt="A decision page that recommends DuckDB over PostgreSQL and SQLite for an analytics store, with the criteria that decide it."></a><br>A database decision · Claude Code</td>
</tr>
<tr>
<td width="50%"><a href="docs/img/downloads.webp"><img src="docs/img/downloads.webp" alt="Weekly npm downloads of React, Vue, Svelte and Angular: each one's weekly figure and growth over 52 weeks, and a line chart of the year in which React climbs far above the rest."></a><br>npm downloads over a year · Claude Code</td>
<td width="50%"><a href="docs/img/hotel.webp"><img src="docs/img/hotel.webp" alt="A website for Ama no Ie, a made-up nine-room inn on the Noto Peninsula, opening with an illustration of the inn by the sea."></a><br>A website for an inn · Codex</td>
</tr>
</table>

The npm figures come from the registry. The other pages use sample data.

## Quick start

On macOS or Linux, paste this into a terminal.

```sh
curl -fsSL https://hitokoma.dev/start.sh | sh
```

On Windows, use PowerShell.

```powershell
irm https://hitokoma.dev/start.ps1 | iex
```

For Claude Desktop, you can open the [bundle](https://github.com/hitokoma-dev/Hitokoma/releases/latest/download/hitokoma-mcp.mcpb) instead.
Claude Desktop asks before installing it. The first time it starts, it starts the hub and
opens the sign-in page.

The installer runs `hitokoma setup`. It starts the hub in the background and asks
before connecting the assistants it finds. It looks for Claude Code, Codex,
Antigravity, Grok Build, VS Code and Cursor, then asks before adding
[the skill](#the-skill) to the ones without it. To choose individual assistants,
answer **no** and follow the instructions it prints.

In the browser, click **Sign in**. If no window opens, run the login command
shown in the terminal. Reopen your assistant in a Git repository and ask it for a page.

> Make me a Hitokoma page of this week's commits.

Open the link your assistant gives you. You can close the terminal.
To connect an assistant you install later, or to update the skill, run `hitokoma setup` again.
Use `~/.local/bin/hitokoma setup` if your shell cannot find the command.

To upgrade, run `hitokoma stop`, copy `~/.hitokoma` and run the installer again. Keep
the copy: a new version may update the database so that an older one can't open it. A
hub with a public address starts again with its `hitokoma setup -public-url` command.
Reconnect your assistant if it doesn't list a new tool.

[Build from source](CONTRIBUTING.md#build-the-hub) ·
[What each assistant can do](#what-each-assistant-can-do) ·
[Connect a web app](docs/cloud.md)

<details>
<summary>Docker, npm, Go and manual setup</summary>

With Docker Compose, run this in a terminal or Windows Command Prompt.

```sh
curl -fsSL https://hitokoma.dev/compose.yaml | docker compose -p hitokoma -f - up -d --wait --wait-timeout 90 && docker exec hitokoma /hitokoma login
```

Open the one-time link and click **Sign in**. The hub uses a named volume
and listens on port 8080 on this computer. Add this command as a local
MCP server in your assistant.

```sh
docker exec -i hitokoma /hitokoma mcp
```

To upgrade, run `docker stop hitokoma`, back up the volume, and run this. If you edited
your own `compose.yaml`, run it with that file in place of `-f -`.

```sh
curl -fsSL https://hitokoma.dev/compose.yaml | docker compose -p hitokoma -f - up -d --pull always --wait --wait-timeout 90
```

With npm, run the following. To upgrade, run `hitokoma stop`, copy `~/.hitokoma` and run
both again.

```sh
npm install -g hitokoma
hitokoma setup
```

With Node 18 or later, an MCP client can also run Hitokoma without installing it:
`npx -y hitokoma mcp -first-run`. The first time, that starts the hub and opens the
sign-in page. A client on Windows that can't start `npx` runs `cmd /c npx` instead.

To install with Go, run the following with the Go bin directory on your PATH.

```sh
go install github.com/hitokoma-dev/hitokoma/cmd/hitokoma@latest
hitokoma setup
```

You can also unpack a [release archive](https://github.com/hitokoma-dev/Hitokoma/releases)
and run `./hitokoma setup` or `.\hitokoma.exe setup` from that folder.
Other local MCP clients can run `hitokoma mcp` over standard input and output.
Use the full path to the program if needed. The website installs it in
`~/.local/bin` or `%LOCALAPPDATA%\Programs\hitokoma`.

</details>

## What each assistant can do

As of December 2026:

| Assistant | Connects with | The skill | Answers you on the page | Headless runs |
| --- | --- | --- | --- | --- |
| Claude Code | `hitokoma setup` | added by setup | wakes when you write, once you approve a subscription ([beta](#wake-claude-code-when-you-write)) | `claude -p --allowedTools 'mcp__hitokoma'` |
| Claude Desktop | the [bundle](https://github.com/hitokoma-dev/Hitokoma/releases/latest/download/hitokoma-mcp.mcpb) | — | when you next ask it | — |
| Codex | `hitokoma setup` | added by setup | when you next ask it | `codex exec -c mcp_servers.hitokoma.default_tools_approval_mode="approve"`, with `--skip-git-repo-check` outside a Git repository |
| Antigravity, Grok Build, VS Code, Cursor | `hitokoma setup`; Cursor, and VS Code on Windows, ask you to confirm | added by setup | when you next ask it | each has its own approval setting |
| ChatGPT, Claude, Gemini, Grok and Grok Bot on the web | a public HTTPS address and OAuth ([guide](docs/cloud.md)) | — | when you next ask it in the app | — |
| Other MCP clients | `hitokoma mcp`, or `npx -y hitokoma mcp -first-run` without installing it ([how](SKILLS/hitokoma/references/connect.md)) | `npx skills add -g hitokoma-dev/Hitokoma` | when you next ask it, or at once if it subscribes to MCP events | — |
| Your own code | the hub's key, with the [Python SDK](sdk/python) or the HTTP API | — | at once, with `page.listen()` | — |

*When you next ask it* means the assistant collects your messages with `wait_for_messages`
when you ask it to, and goes on answering while it waits in that call. Headless runs
refuse the hub's tools under their default permissions. The commands above approve the
hub's tools and change nothing else: every other tool keeps the session's permissions.

## The skill

[`SKILLS/hitokoma`](SKILLS/hitokoma) shows an assistant how to choose a page's style,
publish it in a few calls, fix its warnings, check how it looks and answer you on the
page. It includes two Python scripts for use without MCP.

`hitokoma setup` adds it, once you agree, for the assistants it finds without it,
usually in `~/.claude/skills` for Claude Code, `~/.cursor/skills` for Cursor and
`~/.agents/skills` for the others. Run setup again to update its copies; it leaves a
copy of your own alone. With Docker, or for another assistant:

```sh
npx skills add -g hitokoma-dev/Hitokoma
```

Or copy the folder into `~/.claude/skills/` or `~/.agents/skills/`. For pydantic-ai,
LangChain and the Claude Agent SDK, see
[`references/frameworks.md`](SKILLS/hitokoma/references/frameworks.md).

## Try the incident tracker

With the hub running, open a terminal in a checkout of this repository.
The [example](examples/incident-tracker) uses `uv` and a local set of fictional tickets.

```sh
cd examples/incident-tracker
uv run write_ready_page.py   # Create the page and print its URL
uv run run.py                # Send the current tickets
uv run answer.py             # Listen for questions until you press Ctrl+C
```

Open the printed URL and ask **Which incident is oldest?** The example answers
from the tickets. Press **Acknowledge** on a row, confirm, then run `uv run run.py`
again in another terminal in the same folder to process that action.

<details>
<summary>See the incident tracker</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/page-dark.png">
  <img src="docs/img/page.png" alt="Four open incidents grouped by severity, with two weeks of incident counts.">
</picture>

</details>

## Send it data

Your existing code can update a page with `PUT /api/v1/pages/<name>/data` or
the [Python SDK](sdk/python). For example, in the incident tracker folder, run
`uv run python` and paste the following.

```python
from datetime import UTC, datetime
from hitokoma import Hub
import tickets

now = datetime.now(UTC)
incidents = tickets.open_incidents(now)
with Hub() as hub:
    page = hub.page("incident-tracker")
    page.push({
        "headline": tickets.headline(incidents),
        "incidents": incidents,
        "by_day": tickets.by_day(now),
    }, data_as_of=now)
```

Open tabs update automatically. If a payload fails the page's schema check, the
hub explains why and keeps the last valid data. Read the schema with
`page.get()["data_schema"]` while the hub connection is open.

## Share it

Choose **Share** for a read-only link. Anyone with it sees the page's full data and
every update; the sample and your chat stay private. Visitors see what you do on the
page (ticks, picks, what you type) only if you tick **Show what I've done on the page**.
Links shared before 0.3.0 show it until you change that. **New link** replaces the
link and keeps your choice; **Stop sharing** ends it and resets the choice.

For people on other machines, give the hub a dedicated HTTPS address behind
a tunnel or proxy. Follow the [remote setup instructions](docs/cloud.md).
Review the [security model](SECURITY.md) before exposing the hub.

## Answer it

**Ask** opens a conversation next to the page. Questions wait for the agent.
A running listener can answer immediately. A scheduled agent picks them up on
its next run. Hitokoma itself never calls a model.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/img/chat-dark.png">
  <img src="docs/img/chat.png" alt="The same page with the chat open beside it. In its tables, INC-2041 is marked acknowledged and the next incident has an Acknowledge button. In the chat, the agent has answered a question and confirmed that INC-2041 is acknowledged.">
</picture>

Here is a simple listener for the example page. This one replies with the
current headline to every question after you have sent the first update.

```python
from hitokoma import Hub

with Hub() as hub:
    page = hub.page("incident-tracker")
    for message in page.listen():
        message.reply(page.get()["data"]["headline"])
```

Buttons send a separate action after you confirm. See the
[example's action handler](examples/incident-tracker/run.py) and
[chat listener](examples/incident-tracker/answer.py). MCP clients can use
`wait_for_messages` and `reply`.

### Wake Claude Code when you write

An assistant answers on the page while it waits in `wait_for_messages`. Claude Code can
also subscribe to the hub's `page_message` event, so that an idle session wakes when you
write. Claude Code 2.1.345 and later supports MCP events as a beta.

1. Start Claude Code with events on, in a terminal you opened yourself:
   `CLAUDE_CODE_EXPERIMENTAL_MCP_EVENTS=1 claude`
2. Ask it: *Subscribe to Hitokoma's page_message event for the page incident-tracker,
   and answer me there.*
3. Approve the subscription when Claude Code asks. Only a person can approve it.

While it's subscribed, the page's chat says an agent is listening. Claude Code sets its
own conditions for events: a Pro, Max or Ultra sign-in, an interactive session, Code Mode
off, feature-flag fetching on, no LLM gateway, a model that supports auto mode, a
permission mode other than bypassPermissions or dontAsk, and the hub added as a local
server, as `hitokoma setup` adds it. Connectors on claude.ai don't support events yet.

What a subscription allows:

- When you, the hub's signed-in owner, write on that page, the session gets a hint with
  the page's name and a message id. It gets another if an agent collects your message
  and doesn't reply within two minutes. Only you write the messages: visitors with a
  share link can't.
- Woken, Claude collects your message with `wait_for_messages` and acts on it with the
  permissions you already gave the session, which can include any of the hub's tools.
- Each wake uses your model's quota, and an answer isn't guaranteed. The hub keeps one
  reply per message.
- An app you approved with OAuth can subscribe too, with the agent access it already has.

What it doesn't allow:

- The hub can't run commands, read files or call tools in your session. It sees only
  what Claude sends it.
- The hub sends nothing out. Claude asks it for news, every 2 seconds as the hub
  suggests.

To stop, ask Claude to unsubscribe, end the subscription from `/tasks`, run `/clear`, or
exit. With Remote Control on, a subscription lasts 30 minutes at most.

## Let agents see their pages

```sh
hitokoma preview on
```

Agents can then use `view_page` to see a page at phone and laptop width, with its errors
and warnings, and fix what they see. The hub runs the page in headless Chrome on its own
machine, kept off the network. Drawing it saves nothing, sends no answers and opens no
links. `hitokoma preview off` stops new pictures; one being drawn can finish.
`hitokoma preview status` says whether it's on and, if it is, whether pages can be
drawn here.

It needs Linux with Chrome or Chromium, and a hub that doesn't run as root. The Docker
image has no browser. If you install Chrome while the hub runs, start the hub again.

## Assistants in the cloud

ChatGPT, Claude, Gemini and Grok on the web connect from their makers' servers, so the
hub needs a public HTTPS address first. Assistants on your machine don't. Ask an
assistant on your machine:

> Connect Hitokoma to ChatGPT using hitokoma.dev/connect.md

It follows [the connection guide](SKILLS/hitokoma/references/connect.md). To do it
yourself, see [Connect ChatGPT, Claude, Gemini or Grok](docs/cloud.md): getting an
address, the steps in each app, and what an approved app can and can't do. Each app you
approve has agent access across the hub until you revoke it; none of them wakes when you
write.

## Commands

| Command | Does |
| --- | --- |
| `hitokoma` | Runs the hub at `http://127.0.0.1:8080` with options `-addr`, `-public-url`, `-data-dir`, `-no-open` |
| `hitokoma setup` | Runs the hub in the background and asks before connecting local assistants and adding the skill |
| `hitokoma stop` | Stops the hub. Pages and share links are unavailable until it starts again |
| `hitokoma mcp` | Connects a local assistant over standard input and output. Starts the local hub if needed |
| `hitokoma preview on\|off\|status` | Lets agents see the pages they make, stops that, or says whether it works here |
| `hitokoma login` | Prints a link that signs you in, once |
| `hitokoma key` | Replaces the agent key and invalidates the old one |
| `hitokoma logout` | Signs you out everywhere, and disconnects every app you allowed |
| `hitokoma licenses` | Prints the licences of what it carries |

The hub keeps its data in `~/.hitokoma`. A background hub writes warnings to
`hub.log` there. After a reboot, a local assistant can
start the local hub. To bring back a hub with a public address, run the same
`hitokoma setup -public-url` command again. Docker Compose restarts it for you.

## Good to know

- Use a dedicated hostname with HTTPS for remote access. Browsers share cookies
  between ports on the same host.
- Protect the data folder. It contains the agent key, working share links and
  the contents of your pages. `hitokoma key` rotates the key.
- Opening a replacement share link can also restore access in older tabs in
  the same browser.
- Messages can be delivered more than once. Make action handlers safe to retry.
- On a shared machine use `-no-open` to keep the one-time login link out of
  the browser launch arguments.
- The Claude Desktop bundle carries its own copy of the program and uses the same
  `~/.hitokoma`. Its hub keeps running after Claude quits. To sign in again
  (`hitokoma login`) or stop it (`hitokoma stop`), install the command as in
  [Quick start](#quick-start); it works on the same hub. The bundle's macOS program
  isn't signed with an Apple Developer ID; if macOS won't run it, use the installer.
- A hub that `npx` started also keeps running after the app closes, unless Windows ends it
  with the app. `npx -y hitokoma stop` stops it, `npx -y hitokoma login` signs you in again,
  and `npx -y hitokoma@latest setup` brings it to the newest version. In a project that has
  a `hitokoma` package of its own, `npx` runs that one: install Hitokoma if you work in
  projects you don't trust.

## Develop

[Build and test Hitokoma](CONTRIBUTING.md) · [Architecture and conventions](AGENTS.md) ·
[Changes](CHANGELOG.md) · [Report a security issue privately](SECURITY.md)

## Licence

[Apache-2.0](LICENSE). `hitokoma licenses` prints the licences of the software and fonts
it carries.
