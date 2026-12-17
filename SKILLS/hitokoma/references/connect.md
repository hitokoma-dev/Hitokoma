# Connect an app to Hitokoma

Use this when the owner asks to connect Hitokoma to an app: an assistant on this machine,
or ChatGPT, Claude, Gemini or Grok on the web. Do the steps yourself where you can, and
tell the owner the few they do in their app.

Never ask for, print or pass on a sign-in link or the hub's key. When the owner has to
sign in, they run `hitokoma login` in their own terminal.

## The server command

Every app on this machine runs the same stdio server, named `hitokoma`:

- macOS and Linux: `<path> mcp`, where the path is `command -v hitokoma`, usually
  `~/.local/bin/hitokoma`.
- Windows: `"$env:LOCALAPPDATA\Programs\hitokoma\hitokoma.exe" mcp`.
- Docker: `docker exec -i hitokoma /hitokoma mcp`.
- npm, without installing Hitokoma: `npx -y hitokoma mcp -first-run`, with Node 18 or later.
  The first time, it starts a hub and opens the sign-in page. An app on Windows that can't
  start `npx` runs `cmd /c npx` instead.

No hub installed yet? Install it first: https://hitokoma.dev/llms.txt says how.

## An app on this machine

- **Claude Code, Codex, Antigravity, Grok Build, VS Code or Cursor,** with a native
  install: run `hitokoma setup`. It starts the hub if needed, connects the ones it finds
  and adds this skill. Add `-yes` only once the owner has agreed, since it then asks nobody.
- **Claude Desktop:** the owner opens the bundle, https://github.com/hitokoma-dev/Hitokoma/releases/latest/download/hitokoma-mcp.mcpb,
  and Claude Desktop asks before installing it. The first time it starts, it starts a hub
  if none has run on this machine and opens the sign-in page. With a hub installed
  already, it connects to that one.
- **With Docker,** or any other app: add the server command to the app's MCP settings,
  and the skill with `npx skills add -g hitokoma-dev/Hitokoma`.
  - Claude Code: `claude mcp add -s user hitokoma -- <server command>`.
  - Codex, Antigravity, Grok Build: `codex`, `agy` or `grok` with
    `mcp add hitokoma -- <server command>`.
  - Apps with a JSON file, such as `~/.cursor/mcp.json`: add only the `hitokoma` entry
    under `mcpServers`, with `"command"` and `"args"` split from the server command.
- Tell the owner to restart the app.

## ChatGPT, Claude, Gemini or Grok on the web

These run on their makers' servers, so the hub needs a public https address first. Ask
the owner before you set one up: it puts the hub on the internet. Its pages still need
the owner's sign-in, and each app needs their approval.

1. **The address.** The hub's port is in `~/.hitokoma/url`, usually 8080.
   - With Tailscale: run `tailscale funnel --bg 8080`. The first time, Tailscale may ask
     the owner to allow Funnel, or want `sudo tailscale set --operator=$USER` once. The
     address is in `tailscale funnel status`.
   - With your own domain: forward a dedicated https hostname to the port. Keep the Host
     header, pass every path including `/.well-known/`, and allow 75 seconds a request.
2. **Run the hub at it:** `hitokoma setup -public-url https://<name>`. It restarts the hub
   in the background at that address, still listening on this machine alone. With Docker,
   add `HITOKOMA_PUBLIC_URL: "https://<name>"` under `environment` in `compose.yaml`, and run
   `docker compose -p hitokoma -f compose.yaml up -d --wait` again.
3. **Sign in there.** The owner runs `hitokoma login` (with Docker,
   `docker exec hitokoma /hitokoma login`) and opens the link it prints.
4. **Add it to the app.** Give the owner the address `https://<name>/mcp` and the app's
   steps. Each uses OAuth with automatic registration, with no client ID or secret.
   <!-- app-steps -->
   - ChatGPT, at [chatgpt.com/plugins](https://chatgpt.com/plugins): **Add**, then **Add
     custom MCP server**, with Authentication set to OAuth, then create it as a plugin
     ([help](https://help.openai.com/en/articles/12584461)).
   - Claude.ai: Settings, **Plugins**, **Browse plugins**, **Add**, then **Add custom
     connector** ([help](https://support.claude.com/en/articles/11175166)).
   - [Gemini](https://gemini.google.com/apps), on the web: add it under **Custom apps**,
     choose **Next**, then select it with **@**. Google requires a personal account in the
     US, age 18 or older, English, and History on.
   - [Grok](https://grok.com/connectors): **New Connector**, **Custom**, then sign in.
   - Grok Bot, on desktop: **Connect apps**, then a custom connector of type **Remote
     HTTPS**, with OAuth and no header. On the Allow screen it calls itself Cursor. A
     removed connector's name stays taken, so give a new one another name.
   <!-- /app-steps -->
5. **Allow it.** Hitokoma shows the app and its callback address. The owner checks them
   and chooses **Allow**. A connected app can read and change everything on the hub; the
   owner can revoke it under **Connected apps**. It doesn't wake when the owner writes on
   a page: it answers when they next ask it in the app.

For a person doing this themselves, the guide is
https://github.com/hitokoma-dev/Hitokoma/blob/main/docs/cloud.md.

A hub with a public address isn't started by an assistant. After a restart, the owner
runs `hitokoma setup -public-url https://<name>` again. Funnel keeps its address.
