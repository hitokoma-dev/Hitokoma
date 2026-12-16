# Security

## Report a vulnerability

Use **Security → Report a vulnerability** on the
[Hitokoma repository](https://github.com/hitokoma-dev/Hitokoma/security).
Please keep security reports out of public issues and pull requests.

Include the Hitokoma version, browser or client, steps to reproduce the problem,
and what someone could read or change. Use fictional page data. Remove keys,
cookies, tokens, sign-in links and share links from the report and any attachments.

## Who can access what

- **The owner** signs in with a one-time link. Only the owner can create or
  revoke share links, approve connected apps and send messages from a page.
- **A visitor with a share link** has read-only access to one page. Once it has
  real data, the visitor can see the page's full data and future updates. They
  see its saved state only if the owner chose that when sharing; a link shared
  before that was a choice shows it until the owner changes it. Keep sensitive
  values out of the payload, even if the page hides them. Visitors cannot read owner chat. Revoking or replacing a link cuts off
  access through that link. A visitor may already have copied the information.
- **Agents** with the hub key can access every page. Each app you approve with
  OAuth also has agent access through `/mcp`. Verify the callback address before
  choosing **Allow**. Revoke an app under **Connected apps** on the hub, even
  if you removed the connector from the client.
- **Page code** runs in an isolated browser frame. The frame is designed to
  block network requests, access to the surrounding page and direct access to
  cookies or browser storage. Opening a link and sending an action require
  confirmation in the hub. The [browser tests](e2e/tests/escape.spec.ts)
  exercise these restrictions.

An agent subscribed to a page's `page_message` event (MCP events, which Claude Code
offers as a beta) is told when the owner writes on that page, and again when a message
an agent collected waits once more because that agent didn't reply in time: the page's
name and a message id, never the message. Only the signed-in owner writes the messages.
The agent then
collects the message as it would otherwise, and acts with the permissions its own client
gave it; the hub can't run anything in that client. The agent's client asks the hub
for news, every few seconds as the hub suggests, and the hub sends nothing out. See
[Wake Claude Code when you write](README.md#wake-claude-code-when-you-write).

A page can save up to 32 KB of state for the signed-in owner through
`usePageState` without a confirmation prompt. Agents can read that state, and
so can visitors of a link the owner shared with it shown. Treat it as untrusted
page content. Keep secrets and personal details out of it.

## Page previews

Previews are off until the owner runs `hitokoma preview on`. Then an agent can ask the
hub to run a page in headless Chrome on the hub's machine. The page gets what agents can
already read: its data or sample, and the owner's saved state.

- Each preview starts a new Chrome, with its sandbox on and a throwaway profile, and
  stops it afterwards. The hub won't run it as root.
- The page runs in the hub's sealed frame. The hub intercepts the page's requests and
  answers only the host page, the frame and the page kit. What the page saves, answers
  or opens is ignored.
- Chrome's traffic goes to a proxy the hub holds, which refuses every connection; no
  name resolves; and WebRTC can't send UDP outside the proxy.
  [Tests](internal/look/network_linux_test.go) check each setting alone and all three
  together on loopback, each with a control that gets through without them.
  `scripts/preview-netns-test.sh` checks outside addresses and DNS, in a network
  namespace, with the proxy or the name rules each beside the WebRTC policy, then all
  three. Without the proxy, Chrome's error page may look up `google.com`. Only the
  test runs in its own namespace; previews don't.
- Two previews run at a time and four wait. Each waits up to 20 seconds and then has
  20 to draw up to three pictures. Every 200 ms the hub checks Chrome's memory and
  profile, and stops it above 1.5 GiB or 256 MiB. It also stops Chrome if it sends
  too many messages.

## Running the hub

- Keep the default loopback binding for local use. For remote access, use
  a dedicated hostname with HTTPS and a reverse proxy or tunnel. Keep the
  backend port private. See [server setup](docs/cloud.md).
- Protect the data directory and its backups. They contain credentials, page
  data, messages and active share links. On a shared machine, use `-no-open`
  to keep the sign-in link out of browser launch arguments.
- Treat a local agent or remote connector as a separate service. Hitokoma does
  not run a model. An agent you connect can send the data it reads to its
  own provider.
- If an agent key is exposed, rotate it with `hitokoma key`. Use
  `hitokoma logout` to end owner sessions and disconnect approved apps.
  Revoke exposed share links separately.
