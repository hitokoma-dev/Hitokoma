# Changelog

## Unreleased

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
