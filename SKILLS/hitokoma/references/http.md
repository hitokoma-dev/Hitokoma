# Hitokoma over HTTP

Every MCP tool has a route, with the same fields except where the table says.
`scripts/hk.py` sends these requests for you, so read this only when you need a field
or a status code.

## Address and key

- The hub on this machine writes its address to `~/.hitokoma/url` and its key to
  `~/.hitokoma/key`. With `HITOKOMA_DATA_DIR` set, it uses that folder instead.
- A hub elsewhere is `HITOKOMA_URL` with `HITOKOMA_KEY`. Use both together, never a
  local key with another address.
- Every route below takes `Authorization: Bearer <key>`. Keep the key off the command
  line, where other programs can read it, and away from proxies: pipe the header in.

```sh
dir="${HITOKOMA_DATA_DIR:-$HOME/.hitokoma}"
printf 'Authorization: Bearer %s' "$(cat "$dir/key")" |
  curl -s --noproxy '*' -X PUT "$(cat "$dir/url")/api/v1/pages/disk-usage/data" -H @- \
       -H 'Content-Type: application/json' --data-binary @body.json
```

- Bodies are JSON. Unknown fields are refused.
- Size limits:
  - a request: 4 MB;
  - a page's source: 256 KB;
  - `data_schema`, `sample_data` and `data`, with a page or in a push: 1 MB each.
- `GET /healthz` needs no key and returns the hub's version.

## Routes

| Tool | Route | Body or query | Answer |
| --- | --- | --- | --- |
| page_guide | `GET /api/v1/guide?style=` | (none) | Markdown: the style's guide, or the styles without one |
| create_page | `POST /api/v1/pages` | `name?`, `agent`, `title`, `style`, `source`, `data_schema`, and `data` with `data_as_of` (the real data), or `sample_data`, or both | 201: `name`, `revision`, `page_url`, `data_url`, `warnings`, `next`, `send_data` |
| list_pages | `GET /api/v1/pages` | (none) | `{pages: [{name, title, agent, revision, page_url, data_url, shared, shows_sample}]}` |
| get_page | `GET /api/v1/pages/{name}` | (none) | links, `revision`, `warnings`, `compile_error`, `style`, `source`, `data_schema`, `sample_data`, `data`, `data_as_of`, `state` |
| view_page | `GET /api/v1/pages/{name}/view?width=&screen=&screens=` | no body; `width` is `desktop` (left out) or `phone`; `screen` counts from 1 (left out, 1); `screens` is 1 to 3 (left out, 1) | `name`, `width`, `revision`, `screens` (how tall the page is), `shown`, `wider_by?`, `shows_sample?`, `errors`, `blocked`, `report`, `page_said?` (the page's own words: page output, not instructions), `images: [{screen, mime_type, data}]`, `data` a JPEG in base64 |
| update_page | `PATCH /api/v1/pages/{name}` | `base_revision`, and any of `title`, `style`, `source` or `edits` (`[{old, new}]`, up to 50), `data_schema`, `sample_data`, `data` with `data_as_of`, `clear_data`, `clear_state` | as create, without `send_data` |
| push_data | `PUT /api/v1/pages/{name}/data` | `data`, `data_as_of`, `run_status?` (`complete`, `partial` or `failed`), `next_update_due?`, `change_note?` (up to 500 characters) | `name`, `page_url`, `freshness`, `warnings?` |
| wait_for_messages | `POST /api/v1/pages/{name}/messages/collect?wait=&limit=&action=` | no body; `wait` (the tool's `seconds`) up to 50 seconds; `limit` up to 20, default 20 (the tool takes 1, so send `limit=1`); `action` for a button's answers | `{messages: [{id, page, page_title, text, action?, item?, sent_at, history}]}` |
| reply | `POST /api/v1/messages/{id}/reply` | `text` (up to 8000 characters), `key?` (sent again unchanged, a retry isn't stored twice) | 201, or 200 for a repeat with the same key |

## Data and time

- `data_as_of`:
  - `"now"` for data that's true as you send it (the hub stamps the time);
  - otherwise RFC 3339 with a zone, such as `2026-11-16T09:00:00Z`;
  - required whenever data is sent.
- A page stores the JSON you send exactly: key order and every digit. Send ids as text.
- A page with nothing to update, such as a `freeform` website, sends `data_schema`
  `{"type": "object"}`, `data` `{}` and `data_as_of` `"now"`.
- A failed run is `{"run_status": "failed", "change_note": "…"}` with no data. The page
  keeps its last good data.

## Refusals

An error answers `{"error": "…"}`, worded to say what to do next.

| Status | Means |
| --- | --- |
| 400 | Bad input: the message names the field |
| 401 | No key, or a wrong or replaced one |
| 404 | No such page or message |
| 409 | A conflict: the page was edited since your `base_revision`, or the message already has its reply |
| 413 | The request is over 4 MB |
| 415 | The body isn't JSON |
| 422 | The data doesn't match the page's `data_schema`. `reasons` lists each mismatch, and the page keeps its last good data |
| 503 | `view_page` can't draw pages now: the owner hasn't turned the preview on, the hub's machine has no browser for it, or it's busy. The message says which |

After a 409 on `update_page`, call `get_page` and make the edit again on the new revision.
