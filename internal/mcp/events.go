package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
)

// MCP Events (io.modelcontextprotocol/events): the hub offers one event, page_message, by
// polling only. A client that subscribes asks the hub every few seconds, and starts a
// turn when the owner has typed on the page; see pages.MessageEvents. Polling needs no
// connection held open and nothing sent by the hub on its own, so it works through the
// stdio proxy and behind a plain proxy alike.

// EventsExtension is the extension's name in a server's capabilities.
const EventsExtension = "io.modelcontextprotocol/events"

// eventsRevision is the first protocol revision the extension is defined for.
const eventsRevision = "2026-07-28"

// Error codes the extension adds to JSON-RPC's.
const (
	codeHeaderMismatch = -32020
	codeNotFound       = -32023
)

// ListEventsParams is events/list's request.
type ListEventsParams struct {
	sdk.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

// EventType is one event a server offers, as events/list describes it.
type EventType struct {
	Name          string             `json:"name"`
	Title         string             `json:"title,omitempty"`
	Description   string             `json:"description"`
	Delivery      []string           `json:"delivery"`
	InputSchema   *jsonschema.Schema `json:"inputSchema"`
	PayloadSchema *jsonschema.Schema `json:"payloadSchema"`
}

// ListEventsResult is events/list's answer.
type ListEventsResult struct {
	sdk.ResultBase
	ResultType string      `json:"resultType"`
	Events     []EventType `json:"events"`
}

// PollEventsParams is events/poll's request: one subscription.
type PollEventsParams struct {
	sdk.ParamsBase
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// Cursor is null or absent to start from now.
	Cursor    *string `json:"cursor,omitempty"`
	MaxAgeMs  *int64  `json:"maxAgeMs,omitempty"`
	MaxEvents *int    `json:"maxEvents,omitempty"`
}

// EventOccurrence is one event in a poll's answer.
type EventOccurrence struct {
	EventID   string      `json:"eventId"`
	Name      string      `json:"name"`
	Timestamp string      `json:"timestamp"`
	Data      MessageHint `json:"data"`
}

// MessageHint is page_message's payload: which page, and which message woke it. Never what
// the message says: wait_for_messages hands that out.
type MessageHint struct {
	Page      string `json:"page" jsonschema:"the page's name"`
	MessageID int64  `json:"message_id" jsonschema:"the owner's message that made this event; wait_for_messages hands it out"`
}

// PollEventsResult is events/poll's answer.
type PollEventsResult struct {
	sdk.ResultBase
	ResultType string            `json:"resultType"`
	Events     []EventOccurrence `json:"events"`
	Cursor     *string           `json:"cursor"`
	Truncated  bool              `json:"truncated"`
	HasMore    bool              `json:"hasMore"`
	NextPollMs int64             `json:"nextPollMs"`
}

// MessageEventArgs are page_message's subscription arguments.
type MessageEventArgs struct {
	Page string `json:"page" jsonschema:"the page's name: the event fires when the hub's owner types on this page"`
}

// messageEventDescription is what a model reads when it subscribes. The payload is data,
// so what to do when the event fires is said here.
const messageEventDescription = "A hint that a message the hub's owner typed on this page waits for an answer: " +
	"one just sent, or one an agent collected and didn't answer in time. When it fires, call wait_for_messages " +
	"for the page with seconds 0, reply to each message it returns, and call it again until it returns none; " +
	"then stop, and the next event wakes you. Reply only to message ids you collected. Right after subscribing, " +
	"do the same once: a message may already be waiting."

func messageEventType() EventType {
	return EventType{
		Name:          pages.MessageEvent,
		Title:         "The owner wrote on a page",
		Description:   messageEventDescription,
		Delivery:      []string{"poll"},
		InputSchema:   schemaOf[MessageEventArgs](),
		PayloadSchema: schemaOf[MessageHint](),
	}
}

// rpcError is an error the client is meant to read, with the code the extension gives it.
func rpcError(code int64, msg string) error { return &jsonrpc.Error{Code: code, Message: msg} }

// addEvents registers events/list and events/poll on s.
func addEvents(s *sdk.Server, svc *pages.Service) {
	must(sdk.AddReceivingCustomMethod(s, "events/list",
		func(context.Context, *sdk.ServerSession, *ListEventsParams) (*ListEventsResult, error) {
			return &ListEventsResult{ResultType: "complete", Events: []EventType{messageEventType()}}, nil
		}))
	must(sdk.AddReceivingCustomMethod(s, "events/poll",
		func(ctx context.Context, _ *sdk.ServerSession, in *PollEventsParams) (*PollEventsResult, error) {
			return pollEvents(ctx, svc, in)
		}))
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func pollEvents(ctx context.Context, svc *pages.Service, in *PollEventsParams) (*PollEventsResult, error) {
	if in.Name != pages.MessageEvent {
		return nil, rpcError(codeNotFound, "this hub has one event, page_message; events/list describes it")
	}
	// The arguments are what MessageEventArgs' schema says, keys matched exactly: Go's own
	// decoding would take "Page" for "page", and poll another page than a reader of the
	// schema would think.
	const takes = "page_message takes one argument, the page's name: {\"page\": \"incident-tracker\"}"
	var fields map[string]json.RawMessage
	if json.Unmarshal(in.Arguments, &fields) != nil || len(fields) != 1 {
		return nil, rpcError(jsonrpc.CodeInvalidParams, takes)
	}
	page, ok := exactString(in.Arguments, "page")
	if !ok || page == "" {
		return nil, rpcError(jsonrpc.CodeInvalidParams, takes)
	}
	q := pages.EventsIn{Page: page}
	if in.Cursor != nil {
		if *in.Cursor == "" {
			return nil, rpcError(jsonrpc.CodeInvalidParams, "an empty cursor isn't one the hub gave: send null to start from now")
		}
		q.Cursor = *in.Cursor
	}
	if in.MaxEvents != nil {
		if *in.MaxEvents < 1 {
			return nil, rpcError(jsonrpc.CodeInvalidParams, "maxEvents is at least 1")
		}
		q.Max = *in.MaxEvents
	}
	if in.MaxAgeMs != nil {
		if *in.MaxAgeMs < 0 {
			return nil, rpcError(jsonrpc.CodeInvalidParams, "maxAgeMs is 0 or more")
		}
		age := time.Duration(min(*in.MaxAgeMs, int64(365*24*time.Hour/time.Millisecond))) * time.Millisecond
		q.MaxAge = &age
	}
	out, err := svc.MessageEvents(ctx, q)
	var input *pages.InputError
	switch {
	case errors.Is(err, pages.ErrPageGone), errors.Is(err, pages.ErrNotFound):
		return nil, rpcError(codeNotFound, err.Error())
	case errors.As(err, &input):
		return nil, rpcError(jsonrpc.CodeInvalidParams, input.Msg)
	case err != nil:
		return nil, err
	}
	if len(out.Events) == 0 {
		markQuiet(ctx)
	}
	res := &PollEventsResult{
		ResultType: "complete", Events: make([]EventOccurrence, 0, len(out.Events)), Cursor: &out.Cursor,
		Truncated: out.Truncated, HasMore: out.HasMore, NextPollMs: pages.PollEvery.Milliseconds(),
	}
	for _, e := range out.Events {
		res.Events = append(res.Events, EventOccurrence{
			EventID: e.ID, Name: pages.MessageEvent, Timestamp: e.At.UTC().Format(time.RFC3339),
			Data: MessageHint{Page: e.Page, MessageID: e.MessageID},
		})
	}
	return res, nil
}

// ownRevision is the protocol revision a request carries in its own _meta, as every
// request of eventsRevision and later does; empty when it carries none. The session's
// revision doesn't count: a request without its own is no request of those revisions.
func ownRevision(req sdk.Request) string {
	if !sdk.HasParams(req) {
		return ""
	}
	v, _ := req.GetParams().GetMeta()[sdk.MetaKeyProtocolVersion].(string)
	return v
}

// EventsGate keeps the extension to the revisions it's defined for: events/* is a method
// nobody offers below eventsRevision, and the legacy initialize answer doesn't list it.
// The hub's server and the stdio proxy's both use it.
func EventsGate() sdk.Middleware {
	return func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if strings.HasPrefix(method, "events/") && ownRevision(req) < eventsRevision {
				return nil, rpcError(jsonrpc.CodeMethodNotFound, "events/* needs protocol revision "+eventsRevision+" or later")
			}
			res, err := next(ctx, method, req)
			if err != nil {
				return res, err
			}
			if init, ok := res.(*sdk.InitializeResult); ok && init != nil && init.Capabilities != nil && init.ProtocolVersion < eventsRevision {
				caps := *init.Capabilities
				caps.Extensions = maps.Clone(caps.Extensions)
				delete(caps.Extensions, EventsExtension)
				if len(caps.Extensions) == 0 {
					caps.Extensions = nil
				}
				init.Capabilities = &caps
			}
			return res, err
		}
	}
}

// quietKey marks a request whose log line is routine: a poll that found nothing, which a
// subscribed client makes every few seconds.
type quietKey struct{}

// WithQuietLog returns ctx with room for that mark, and a func that reports whether the
// request was marked. The request log logs a marked request only when debugging.
func WithQuietLog(ctx context.Context) (context.Context, func() bool) {
	q := new(atomic.Bool)
	return context.WithValue(ctx, quietKey{}, q), q.Load
}

func markQuiet(ctx context.Context) {
	if q, ok := ctx.Value(quietKey{}).(*atomic.Bool); ok {
		q.Store(true)
	}
}

// checkEventName refuses an events/poll whose Mcp-Name header isn't the event its body
// names, as the extension requires of a server on streamable HTTP: a proxy or gateway may
// route on the header. The SDK checks the header for tools, resources and prompts only.
func checkEventName(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Mcp-Method") != "events/poll" ||
			r.Header.Get("Mcp-Protocol-Version") < eventsRevision {
			// The SDK refuses a body whose method isn't its Mcp-Method.
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxPollBody+1))
		_ = r.Body.Close()
		if err != nil {
			http.Error(w, "the request couldn't be read: send it again", http.StatusBadRequest)
			return
		}
		// Keys are matched exactly, as the SDK matches them: Go's own decoding would take
		// "Name" for "name", and check another field than the one the SDK reads.
		var msg map[string]json.RawMessage
		if len(body) > maxPollBody {
			writeRPCError(w, nil, jsonrpc.CodeInvalidParams, "an events/poll request is a few hundred bytes; this one is too big: send only name, arguments, cursor, maxEvents and maxAgeMs")
			return
		}
		if json.Unmarshal(body, &msg) != nil || msg == nil {
			writeRPCError(w, nil, jsonrpc.CodeParseError, "the request isn't a JSON object: send one JSON-RPC request as an object")
			return
		}
		name, ok := exactString(msg["params"], "name")
		header, valid := headerName(r.Header.Values("Mcp-Name"))
		switch {
		case !ok:
			writeRPCError(w, msg["id"], jsonrpc.CodeInvalidParams, "events/poll takes params.name, the event's name, as a string")
			return
		case !valid || header != name:
			writeRPCError(w, msg["id"], codeHeaderMismatch,
				"the Mcp-Name header must be the event the request names in params.name")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

// exactString reads the string under key in a JSON object, matching the key exactly. A
// null is no string: the SDK's decoder would skip it and keep an earlier value.
func exactString(object json.RawMessage, key string) (string, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(object, &fields) != nil {
		return "", false
	}
	raw := bytes.TrimSpace(fields[key])
	var v string
	if string(raw) == "null" || json.Unmarshal(raw, &v) != nil {
		return "", false
	}
	return v, true
}

// headerName is the event an Mcp-Name header names, as the SDK reads such a header: sent
// once, and as written or, for a name a header can't carry, as =?base64?…?=. A value that
// only starts like that form is written as it is. ok is false when the header names
// nothing.
func headerName(values []string) (name string, ok bool) {
	if len(values) != 1 {
		return "", false
	}
	v := values[0]
	if strings.HasPrefix(v, "=?base64?") && strings.HasSuffix(v, "?=") && len(v) >= len("=?base64??=") {
		b, err := base64.StdEncoding.DecodeString(v[len("=?base64?") : len(v)-len("?=")])
		return string(b), err == nil
	}
	return v, true
}

// maxPollBody is more than any events/poll needs: a page's name, a cursor and _meta.
const maxPollBody = 64 << 10

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int64, msg string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg},
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write(b)
}
