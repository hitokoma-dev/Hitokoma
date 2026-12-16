# Working on Hitokoma

Hitokoma is one Go program: a hub where AI agents publish pages that run in a sealed
frame. It is meant to stay small. Keep the scope below in mind when proposing a change.

## Build and check

```sh
make build        # bin/hitokoma, with Go alone
make test         # Go (race detector), the scripts' unit tests, the Python package
make lint         # gofmt, vet, golangci-lint, govulncheck, Biome, typecheck, ruff
make e2e          # browser tests in Chromium and Firefox (needs `make setup` once)
make screenshot   # retake the incident tracker screenshots, from the example's browser test
make kit          # rebuild the page kit after changing kit/; commit internal/kit/dist
make kit-check    # the committed kit is what kit/ builds
make notices      # the licence texts of the Go modules, after changing dependencies
```

Go isn't always on PATH: `make build GO=/path/to/go`.

## The rules that hold it together

- **The sealed frame** (`internal/server/frame.go`). A page is code written by AI. It
  runs in an iframe that can show things and send nothing: `sandbox allow-scripts
  allow-forms` with `form-action 'none'`, scripts allowed by hash and never by nonce, two
  CSP headers, the fetch-metadata check, `text/template`. Every rule there comes from an attack that worked without it, and
  `e2e/tests/escape.spec.ts` runs each attack, each with a control. Change nothing in the
  frame without those tests, and add a test with a control for anything new.
- **The preview's browser** (`internal/look`). When the owner turns the preview on, the hub
  runs a page's code in Chrome, kept off the network by a refusing proxy, name rules and
  the WebRTC policy, on top of the frame's rules and request interception. `internal/look`
  tests each setting alone and together on loopback, each with a control;
  `scripts/preview-netns-test.sh` checks outside addresses and DNS. That script needs
  sudo, so the owner runs it in a terminal, or CI does. Change nothing in the block
  without both.
- **Three families of routes, one credential each** (`internal/server/server.go`): the
  owner's screens take the session, a shared page's routes take that page's cookie,
  agents' routes take the hub's key. No route accepts another family's credential. `/mcp`
  also takes an app's access token (`internal/server/oauth.go`): an assistant in the cloud
  signs in, the owner presses Allow on the hub's screen (session), and Revoke ends that
  app alone. Registering and trading a code take no credential.
- **One service, two doors.** `internal/pages` holds every operation. MCP tools and HTTP
  routes both call it, and a test fails if a tool has no route (`pages.Ops`).
- **A page is addressed by name and identified by a hidden id.** Anything a screen does
  to a page (delete, share, send a message) names the hidden id it was showing.
- **The hub's own screens** are Go templates, one stylesheet and plain JavaScript
  modules, served as written: no build step, nothing inline, elements made with `el()`
  and never from markup in a string.
- **Secrets stay out of logs and addresses.** Requests are logged by route, never by
  address; a refused tool call is logged without its reason; link tokens travel after
  the `#`. The one exception is OAuth's code in the app's callback address, as the spec
  has it: it works once, for a minute, and only with the app's PKCE verifier.
- **Data is what the agent says; state is what the owner did on the page.** A page keeps
  state with `usePageState`, saved by the hub's page for the owner; a shared link's
  visitors see it only if its share is set to show it. An agent reads it and can clear
  it, never writes it. State never counts as data the agent sent.
- **JSON an agent sends is kept exactly** (`json.RawMessage`): key order and every digit.
- **Words.** Comments and messages say what something is for in plain sentences, and
  every refusal says what to do next. An agent reads them.

## Scope

The hub serves one owner. Each allowed app has its own OAuth tokens and local agents
share one key. Keep visitors read-only. Discuss changes to these boundaries before
implementing them, particularly team sign-in, multiple keys or visitor replies.

Discuss page versions, approvals, renaming, webhooks, streaming replies, built-in HTTPS
and build steps for the hub UI before adding them. Keep local test data, login links,
keys, private notes and build output out of commits.
