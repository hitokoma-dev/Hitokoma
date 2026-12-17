# Hitokoma

A self-hosted home for the pages your agents build. Hitokoma runs as one program on your
machine. Claude Code, Codex, VS Code, Cursor and other MCP clients connect to it, and you
open the pages they make in your browser.

```sh
npm install -g hitokoma
hitokoma setup
```

Setup starts the hub in the background, asks before connecting the assistants it finds,
and opens the sign-in page. Then ask your assistant for a page:

> Make me a Hitokoma page of this week's commits.

## Any other MCP client

Have it run this over standard input and output:

```sh
npx -y hitokoma mcp -first-run
```

The first time, it starts a hub on your machine and opens its sign-in page. The hub keeps
running after the client closes, unless Windows ends it with the client. To stop it, run
`npx -y hitokoma stop`. A client on Windows that can't start `npx` runs `cmd /c npx` instead.

## What it installs

This package picks the program for your system (macOS, Linux or Windows, x64 or arm64)
from one of the `@hitokoma/` packages. It has no install script and downloads nothing
else. The hub listens on 127.0.0.1 alone and keeps pages, data and messages in
`~/.hitokoma`.

[Documentation and source](https://github.com/hitokoma-dev/Hitokoma) ·
[Website](https://hitokoma.dev) ·
[Privacy](https://hitokoma.dev/privacy) ·
[Report a problem](https://github.com/hitokoma-dev/Hitokoma/issues)
