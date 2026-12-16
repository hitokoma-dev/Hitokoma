# Contributing to Hitokoma

If a change affects who can see or edit a page, please read
[SECURITY.md](SECURITY.md) first. Report suspected vulnerabilities privately.

For a bug, include a small reproduction with fictional data. For a larger change,
open an issue describing what you want to do with a page and where you get stuck.
[AGENTS.md](AGENTS.md) explains the project structure and design constraints.

## Build the hub

Use Go 1.27.5 or a later patch in the 1.27 series. The compiled page kit is
checked in, so the hub builds with Go alone.

```sh
make build
./bin/hitokoma -addr 127.0.0.1:8081 -data-dir ./data -no-open
```

Open the sign-in link in the terminal. The separate data folder keeps local test
pages out of your usual hub. Stop the process with Ctrl+C after testing.

## Run the checks

Use Node.js 26, npm, uv and a C compiler for the Go race detector. The commands
below run from the repository root. Browser tests start their own hub.

```sh
make setup
npx playwright install chromium firefox
make lint
make test
make build
make example
make e2e
```

- For changes under `kit/`, run `make kit` and include the updated
  `internal/kit/dist/` files. After committing, run `make kit-check`.
- For a change to Go dependencies, run `make notices` and review
  `internal/licenses/go.txt`. Check the result with `make notices-check`.
- For a change to a permission boundary, include a browser test that checks
  both the allowed and the refused case.
- The preview's tests (`internal/look`) skip when no Chrome or Chromium is found;
  `HITOKOMA_PREVIEW_TESTS=required make test` makes that a failure. For a change to
  its network block, also run `scripts/preview-netns-test.sh` in a Linux terminal. It
  uses sudo to make a network namespace, then runs the test as you.
- To update the incident tracker images in the README, run `make screenshot`
  and inspect both themes.

## Open a pull request

Explain what changed for the user and which checks you ran. Include a regression
test for a bug fix when possible. Check the staged diff for credentials, real
page data, private links, local paths and unrelated files. Git records your
author and committer email in each commit. Use a GitHub-provided `noreply`
address before committing if you want to keep your personal address private.
