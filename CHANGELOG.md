# Changelog

## 0.4.0 - unreleased

- Claude Code can wake when you write on a page: subscribe it to the `page_message` MCP
  event (beta). See [Wake Claude Code when you write](README.md#wake-claude-code-when-you-write).
- The README has a table of what each assistant can do.
- [docs/cloud.md](docs/cloud.md) guides connecting ChatGPT, Claude, Gemini and Grok.
- The skill knows the event. Run `hitokoma setup` again to update its copies.
- Assistants show Hitokoma's name and icon, and each tool says whether it only reads or replaces something.
- Claude Desktop installs Hitokoma from one file, `hitokoma-mcp.mcpb`, attached to each
  release. Hitokoma is listed in the MCP Registry as `io.github.hitokoma-dev/hitokoma`.
- MCP library 1.9.1.

## 0.3.0 - 2026-12-16

- Share asks whether visitors see what you did on a page. It starts off; links shared
  before 0.3.0 keep showing it until you change it.
- Agents can look at the pages they make with `view_page`. Turn it on with
  `hitokoma preview on`; it needs Linux and Chrome or Chromium.
- The `freeform` style gives a page a look of its own, for websites and decks.
- 0.3.0 updates the database, and 0.2.0 can't open it afterwards: back up `~/.hitokoma`
  before upgrading.

## 0.2.0 - 2026-12-16

- `hitokoma setup` offers to add the [Hitokoma skill](SKILLS/hitokoma) to the assistants it finds.
- Running setup again updates the copies it added. Other copies are left alone.
- With Docker: `npx skills add -g hitokoma-dev/Hitokoma`.

## 0.1.0 - 2026-12-16

### Initial release

- Run a single self-hosted hub with local SQLite storage and a built-in page compiler.
- Run `hitokoma setup` to start the hub and connect installed assistants with your approval.
- Create pages from an MCP client, the HTTP API or the Python SDK. Start with
  real data or a labelled sample.
- Push JSON updates to open pages and save interactions such as checked items
  across reloads.
- Ask questions beside a page and send confirmed button actions to an agent.
  Messages wait for the agent to collect them.
- Share a live, read-only page through a revocable link. Connect remote MCP
  clients with OAuth.
- Try the [incident tracker](examples/incident-tracker) using local sample
  tickets and a rule-based listener.
