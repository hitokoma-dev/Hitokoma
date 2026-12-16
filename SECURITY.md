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

A page can save up to 32 KB of state for the signed-in owner through
`usePageState` without a confirmation prompt. Agents can read that state, and
so can visitors of a link the owner shared with it shown. Treat it as untrusted
page content. Keep secrets and personal details out of it.

## Running the hub

- Keep the default loopback binding for local use. For remote access, use
  a dedicated hostname with HTTPS and a reverse proxy or tunnel. Keep the
  backend port private. See [server setup](README.md#assistants-in-the-cloud).
- Protect the data directory and its backups. They contain credentials, page
  data, messages and active share links. On a shared machine, use `-no-open`
  to keep the sign-in link out of browser launch arguments.
- Treat a local agent or remote connector as a separate service. Hitokoma does
  not run a model. An agent you connect can send the data it reads to its
  own provider.
- If an agent key is exposed, rotate it with `hitokoma key`. Use
  `hitokoma logout` to end owner sessions and disconnect approved apps.
  Revoke exposed share links separately.
