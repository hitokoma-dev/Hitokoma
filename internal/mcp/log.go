package mcp

// Logging each tool call, since the request log shows only POST /mcp.

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
)

// logToolCalls records each tool call: the tool, the page when there is one, and whether
// the hub refused it, with the reason the model was given; and each events/poll that woke
// an agent or was refused. Without it, the request log shows only POST /mcp, and nobody
// can tell which tool ran or why a page was refused.
func logToolCalls(log *slog.Logger) sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if method == "events/poll" {
				return logPoll(ctx, log, next, method, req)
			}
			call, ok := req.(*sdk.CallToolRequest)
			if !ok {
				return next(ctx, method, req)
			}
			start := time.Now()
			res, err := next(ctx, method, req)
			// A tool's name is whatever was sent: one that isn't a tool of this hub could be
			// a secret pasted into the wrong place, and the error for it repeats it.
			tool, known := call.Params.Name, false
			for _, op := range pages.Ops {
				known = known || op.Tool == tool
			}
			if !known {
				log.Info("mcp tool refused", "tool", "unknown", "duration_ms", time.Since(start).Milliseconds())
				return res, err
			}
			attrs := []any{"tool", tool}
			result, _ := res.(*sdk.CallToolResult)
			// What the owner wrote, and replies to them, never reach the log: a refusal of a
			// message tool can quote its arguments (a schema error names the bad value), and
			// a refused call's page is whatever the model sent.
			private := call.Params.Name == "reply" || call.Params.Name == "wait_for_messages"
			refused := err != nil || (result != nil && result.IsError)
			// Only what could be a page's name is logged: an argument is whatever the model
			// sent, and a key or a link pasted there must not reach the log.
			if name := pageOf(call, result); pages.IsName(name) && (!private || !refused) {
				attrs = append(attrs, "page", name)
			}
			if n := warningsOf(result); n > 0 {
				attrs = append(attrs, "warnings", n)
			}
			attrs = append(attrs, "duration_ms", time.Since(start).Milliseconds())
			switch {
			case err != nil && private:
				log.Warn("mcp tool failed", attrs...)
			case err != nil:
				log.Warn("mcp tool failed", append(attrs, "err", err)...)
			case result != nil && result.IsError:
				// That it was refused, and never why: a refusal quotes what was sent, and
				// what was sent can be a secret pasted into the wrong field. The caller has
				// the reason.
				log.Info("mcp tool refused", attrs...)
			default:
				log.Info("mcp tool", attrs...)
			}
			return res, err
		}
	}
}

// pageOf finds the page a call is about: named in its arguments (name, or page for the
// message tools), or in the hub's answer to create_page, which may have made the name.
func pageOf(call *sdk.CallToolRequest, result *sdk.CallToolResult) string {
	var ref struct {
		Name string `json:"name"`
		Page string `json:"page"`
	}
	if json.Unmarshal(call.Params.Arguments, &ref) == nil && (ref.Name != "" || ref.Page != "") {
		return ref.Name + ref.Page
	}
	if result != nil && result.StructuredContent != nil {
		if b, err := json.Marshal(result.StructuredContent); err == nil && json.Unmarshal(b, &ref) == nil {
			return ref.Name + ref.Page
		}
	}
	return ""
}

// warningsOf counts the warnings in a tool's answer, so the log shows how often pages
// come back with something to fix.
func warningsOf(result *sdk.CallToolResult) int {
	if result == nil || result.StructuredContent == nil {
		return 0
	}
	var out struct {
		Warnings []string `json:"warnings"`
	}
	if b, err := json.Marshal(result.StructuredContent); err == nil && json.Unmarshal(b, &out) == nil {
		return len(out.Warnings)
	}
	return 0
}

// logPoll records a poll that found something, by page, and one that was refused, without
// why: the reason repeats a cursor or a name, whatever was sent. A poll that found nothing
// is the request log's, at debug.
func logPoll(ctx context.Context, log *slog.Logger, next sdk.MethodHandler, method string, req sdk.Request) (sdk.Result, error) {
	start := time.Now()
	res, err := next(ctx, method, req)
	if err != nil {
		log.Info("mcp event refused", "event", "events/poll", "duration_ms", time.Since(start).Milliseconds())
		return res, err
	}
	if out, ok := res.(*PollEventsResult); ok && len(out.Events) > 0 {
		attrs := []any{"event", pages.MessageEvent, "events", len(out.Events)}
		if page := out.Events[0].Data.Page; pages.IsName(page) {
			attrs = append(attrs, "page", page)
		}
		log.Info("mcp event", attrs...)
	}
	return res, err
}
