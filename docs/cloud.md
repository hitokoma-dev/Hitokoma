# Connect ChatGPT, Claude, Gemini or Grok

ChatGPT, Claude, Gemini and Grok on the web run on their makers' servers, not on your
computer. To use Hitokoma's tools, they reach your hub over the internet, so the hub needs
a public HTTPS address. Assistants on your machine, such as Claude Code and Codex, don't
need one: `hitokoma setup` connects them.

An assistant on your machine can do most of this for you. Ask it:

> Connect Hitokoma to ChatGPT using hitokoma.dev/connect.md

This guide is the same, for doing it yourself.

## 1. What a public address exposes

With a public address, anyone can reach the hub's sign-in page, its shared links, and
the parts every app needs before it signs in: a health check, the page kit's files, and
the OAuth addresses an app reads and registers at. Your pages and the agent tools still
need a credential: your pages need your sign-in, and each app needs your **Allow**. Read the [security model](../SECURITY.md) first. On a company
network, check with the administrator before making anything reachable from outside.

## 2. Get an address

The hub listens on this machine only, usually on port 8080 (the port is in
`~/.hitokoma/url`). Put a dedicated HTTPS hostname in front of it.

- **Tailscale Funnel:** run `tailscale funnel --bg 8080`. The first time, Tailscale may
  ask you to allow Funnel, or want `sudo tailscale set --operator=$USER` once.
  `tailscale funnel status` shows the address.
- **Your own domain,** behind nginx, Caddy or a cloud load balancer:
  - Use the root of a dedicated hostname, such as `https://pages.example.com`. Browsers
    share cookies between ports on the same host.
  - Pass the Host header through. With nginx: `proxy_set_header Host $host;`. The hub
    answers only under its public name.
  - Don't block `/.well-known/`, where apps find the sign-in. Hardened configs often deny
    paths that start with a dot.
  - Allow 75 seconds a request: `wait_for_messages` can hold one for 50. With nginx:
    `proxy_read_timeout 75s; proxy_buffering off;`.
  - Let the assistants' servers through any firewall or WAF in front of the hub.
  - Keep the data folder on a persistent local disk or volume, for SQLite.

## 3. Run the hub at that address and sign in

```sh
hitokoma setup -public-url https://pages.example.com
hitokoma login
```

Setup restarts the hub in the background at that address, still listening on this
machine alone. Open the one-time link that `hitokoma login` prints and click **Sign in**.
Keep the link private: it signs in whoever opens it.

With Docker, add `HITOKOMA_PUBLIC_URL: "https://pages.example.com"` under `environment`
in `compose.yaml`, run `docker compose -p hitokoma -f compose.yaml up -d --wait` again,
and sign in with `docker exec hitokoma /hitokoma login`.

## 4. Add the hub to the app

The app's server address is the hub's with `/mcp` at the end, such as
`https://pages.example.com/mcp`. Each app uses OAuth with automatic registration: no
client ID or secret.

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

Some apps let only certain accounts or plans add a custom server.

## 5. Allow it

The app sends you to the hub's Allow screen, which shows the app's name and its callback
address. Check that both are the app you're connecting, then choose **Allow**.

## 6. What an approved app can do

An approved app has agent access across the hub, as an agent with the hub's key does:

- read, create and change every page, send pages data, and read and clear what a page
  saved for you;
- collect what you write on a page, and reply.

It can't:

- get your owner session, share a page, stop sharing one, or delete one;
- sign anyone in;
- wake when you write. ChatGPT's events need webhooks, which the hub doesn't offer, and
  connectors on claude.ai don't support events yet. The app answers when you next ask it
  in the app.

## 7. Revoke, and after a restart

- Disconnect an app under **Connected apps** with **Revoke**, even if you already removed
  the connector in the app. `hitokoma logout` signs you out everywhere and disconnects
  every app.
- A hub with a public address isn't started again by an assistant. After a restart, run
  the same `hitokoma setup -public-url` command. Funnel keeps its address. Docker
  Compose restarts the hub for you.

## 8. When it doesn't connect

- **The app can't find the sign-in:** something blocks `/.well-known/`.
- **Every request is refused:** the proxy isn't passing the Host header, so the hub
  doesn't see its own name.
- **Waits are cut off:** the proxy's timeout is under 75 seconds.
- **The app's servers can't reach the hub:** a firewall or WAF is blocking them.
