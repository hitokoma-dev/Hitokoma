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

Ask your assistant to make a page showing this week's deploys. Close the chat.
Your build pipeline can keep sending results to the page. When a deploy rolls back,
open **Ask** beside the failed build. Your agent gets the question the next time
it checks in.

[![Watch the demo. The deploy log shows a checkout rollback on Friday and the version it replaced.](docs/img/demo.webp)](https://hitokoma.dev/#how)

Hitokoma runs as one binary on your machine. Connect Claude Code, Codex or another
MCP client, or use the HTTP API or [Python SDK](sdk/python). The hub stores pages,
data and conversations locally. You decide which agents can access them.

You can also build a tool you use directly. Mark an invoice paid, reload the page
and the mark stays there. [Try the incident tracker](#try-the-incident-tracker)
with no model or API subscription. A page can also have a look of its own, such as a
small website or a slide deck.

## Quick start

On macOS or Linux, paste this into a terminal.

```sh
curl -fsSL https://hitokoma.dev/start.sh | sh
```

On Windows, use PowerShell.

```powershell
irm https://hitokoma.dev/start.ps1 | iex
```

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
[Connect a web app](#assistants-in-the-cloud) ·
[Other MCP clients](SKILLS/hitokoma/references/connect.md)

<details>
<summary>Docker, Go and manual setup</summary>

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

Choose **Share** for a read-only link. Anyone with the link can see the full
page data and future updates. What you do on the page (its saved state: ticks,
picks, what you type into it) stays yours unless you tick **Show what I've done
on the page**. A link shared before that was a choice shows it until you change
it. The sample and owner chat stay private. **Stop sharing** or create a
replacement link to revoke the old one. **New link** keeps your choice;
**Stop sharing** resets it.

For people on other machines, give the hub a dedicated HTTPS address behind
a tunnel or proxy. Follow the [remote setup instructions](#assistants-in-the-cloud).
Review the [security model](SECURITY.md) before exposing the hub.

## Let agents see their pages

```sh
hitokoma preview on
```

Agents can then use `view_page` to see a page at phone and laptop width, with its errors
and warnings, and fix what they see. The hub runs the page in headless Chrome on its own
machine, kept off the network. Drawing it saves nothing, sends no answers and opens no
links. `hitokoma preview off` stops new pictures; one being drawn can finish.
`hitokoma preview status` says whether it's on and whether a browser can be found.

It needs Linux with Chrome or Chromium, and a hub that doesn't run as root. The Docker
image has no browser. If you install Chrome while the hub runs, start the hub again.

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

## Assistants in the cloud

For a web app using a remote MCP URL, use a dedicated HTTPS address the app
can reach. On a company network, check with the administrator before making a
hub reachable from outside. Use your existing proxy or a tunnel you control.

Replace the example address with yours. For a native installation, run the
following commands. For Docker, set `HITOKOMA_PUBLIC_URL` on the hub service
and follow the [Docker instructions](SKILLS/hitokoma/references/connect.md).

```sh
hitokoma setup -public-url https://pages.example.com
hitokoma login
```

Sign in at the one-time link. In the app's connector settings, use the
hub's address with `/mcp` at the end, such as `https://pages.example.com/mcp`.
Choose OAuth and check the callback address before pressing **Allow**.
Keep the one-time link private.

Each approved app has agent access across the hub. Use **Revoke** in **Connected apps**
to disconnect it, even if you have already removed the connector in the client.
`hitokoma logout` ends all owner sessions and approved app connections.

<details>
<summary>On a server of your own, behind nginx, Caddy or a cloud load balancer</summary>

- Start the hub with `-public-url https://pages.example.com` using the root of
  a dedicated hostname.
- Pass the Host header through. With nginx use `proxy_set_header Host $host;`. The hub answers
  only under its public name.
- Don't block `/.well-known/`, where apps find the sign-in. Hardened configs often deny
  paths that start with a dot.
- `wait_for_messages` can hold a request for 50 seconds. Allow 75 seconds on
  the proxy or load balancer. With nginx use `proxy_read_timeout 75s; proxy_buffering off;`.
- Let the assistants' servers through any firewall or WAF in front of the hub.
- Keep the data folder on a persistent local disk or volume for SQLite.

</details>

## The skill

[`SKILLS/hitokoma`](SKILLS/hitokoma) shows an assistant how to make a page, respond to
warnings and answer the owner. It includes two Python scripts for use without MCP.

`hitokoma setup` adds it, once you agree, for the assistants it finds without it: in
`~/.claude/skills` for Claude Code, `~/.cursor/skills` for Cursor, and `~/.agents/skills`,
which the others read. Run setup again to bring its copies up to date. A copy you put
there yourself stays as it is, and setup adds none where it would take that copy's place.
With Docker, or for another assistant:

```sh
npx skills add -g hitokoma-dev/Hitokoma
```

Or copy the folder into `~/.claude/skills/` or `~/.agents/skills/`. For pydantic-ai,
LangChain and the Claude Agent SDK, see
[`references/frameworks.md`](SKILLS/hitokoma/references/frameworks.md).

<details>
<summary>Headless runs with <code>codex exec</code> and <code>claude -p</code></summary>

Headless `codex exec` refuses the hub's tools under its default approval policy. To
approve them, and only them, add `-c mcp_servers.hitokoma.default_tools_approval_mode="approve"`
(or that setting under `[mcp_servers.hitokoma]` in Codex's config). Headless `claude -p`
does the same under its default permissions. Add `--allowedTools 'mcp__hitokoma'`.

</details>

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

## Develop

[Build and test Hitokoma](CONTRIBUTING.md) · [Architecture and conventions](AGENTS.md) ·
[Changes](CHANGELOG.md) · [Report a security issue privately](SECURITY.md)

## Licence

[Apache-2.0](LICENSE). `hitokoma licenses` prints the licences of the software and fonts
it carries.
