GO ?= go
GOFMT ?= gofmt

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
PKG := github.com/hitokoma-dev/hitokoma/internal/version
LDFLAGS := -s -w -X $(PKG).Version=$(VERSION) -X $(PKG).Commit=$(COMMIT)

GOLANGCI_LINT := github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.9.0

GORELEASER := github.com/goreleaser/goreleaser/v2@v2.20.3

.PHONY: notices notices-check build setup kit kit-check test example e2e screenshot lint snapshot mcpb npm clean

# The hub: one static binary. It needs only Go: the page kit's built files are committed
# in internal/kit/dist.
build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/hitokoma ./cmd/hitokoma

# Node packages, for changing the page kit and for the browser tests.
setup:
	npm ci

# Rebuild the page kit after changing kit/. Commit internal/kit/dist with the change.
kit:
	npm run build -w kit

# The committed kit is what kit/ builds: nothing changed, added or left behind.
kit-check: kit
	@out="$$(git status --porcelain -- internal/kit/dist)"; if [ -n "$$out" ]; then \
		echo "internal/kit/dist isn't what kit/ builds; run make kit and commit it:"; echo "$$out"; exit 1; fi

# The licence texts of the Go modules hitokoma links, for `hitokoma licenses`.
notices:
	$(GO) run ./internal/licenses/gen

# Fails if the committed licence texts aren't what a fresh run writes: a dependency was
# added or changed without them.
notices-check: notices
	git diff --exit-code -- internal/licenses/go.txt

test:
	$(GO) test -race ./...
	node --test internal/ui/jstest/ packaging/npm/test/
	uv run --locked --directory sdk/python pytest -q

# Browser tests against the real binary, in Chromium and Firefox. First time:
# npx playwright install chromium firefox
e2e: build
	npm test -w e2e

# The README's pictures, light and dark: the example's own browser test takes them once
# it has run the example end to end, so they show what the example makes.
screenshot: build
	HITOKOMA_SHOT="$(CURDIR)/docs/img" npm test -w e2e -- --project chromium -g "the example agent"

lint:
	@out="$$($(GOFMT) -l cmd internal skill.go)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...
	$(GO) run $(GOLANGCI_LINT) run
	$(GO) run $(GOVULNCHECK) ./...
	npx biome check .
	npm run typecheck
	uv run --locked --directory sdk/python ruff check .
	uv run --locked --directory sdk/python ruff format --check .
	uv run --locked --directory sdk/python ruff check --config pyproject.toml ../../SKILLS
	uv run --locked --directory sdk/python ruff format --check --config pyproject.toml ../../SKILLS

# The example's tests. The ones that need a hub use bin/hitokoma, so build first.
example:
	uv run --locked --directory examples/incident-tracker --group dev --group pydantic-ai pytest -q

# The files a release would hold, in dist/, built here and published nowhere. The MCP
# bundle is in build/.
snapshot:
	$(GO) run $(GORELEASER) release --snapshot --clean --skip=publish

# The MCP bundle alone, in build/hitokoma-mcp.mcpb, checked with the MCPB tool.
mcpb:
	GO=$(GO) $(GO) run ./packaging/mcpb -version 0.0.0-dev -commit $(COMMIT)
	cd build && rm -rf check && mkdir check && cd check && unzip -q ../hitokoma-mcp.mcpb && \
		npx --yes @anthropic-ai/mcpb@2.1.2 validate manifest.json

# The npm packages alone, in build/npm, and packed as npm would send them in
# build/npm-packed. scripts/npm-check.py installs from those.
npm:
	GO=$(GO) $(GO) run ./packaging/npm -version 0.0.0-dev -commit $(COMMIT)
	rm -rf build/npm-packed && mkdir build/npm-packed
	for folder in build/npm/*; do npm pack --silent --pack-destination build/npm-packed "./$$folder" || exit 1; done

clean:
	rm -rf bin build dist kit/.gen
