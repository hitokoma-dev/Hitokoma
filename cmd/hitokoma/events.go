package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	hubmcp "github.com/hitokoma-dev/hitokoma/internal/mcp"
)

// MCP events through `hitokoma mcp`: events/list and events/poll go to the hub as the
// assistant sent them, and the hub's answers come back as the hub wrote them. The hub
// keeps nothing for a subscription but the cursor the client holds, so nothing is kept
// here either.

// eventMethods are the extension's methods the hub serves: polling, and the list.
var eventMethods = []string{"events/list", "events/poll"}

// eventParams are an events/* request's params, passed on unread. The assistant's _meta
// (its protocol version and name) stays here: the link to the hub has its own.
type eventParams struct {
	sdk.ParamsBase
	fields map[string]json.RawMessage
}

func (p *eventParams) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &p.fields); err != nil {
		return err
	}
	if meta, ok := p.fields["_meta"]; ok {
		delete(p.fields, "_meta")
		return json.Unmarshal(meta, &p.Meta)
	}
	return nil
}

func (p *eventParams) MarshalJSON() ([]byte, error) { return withMeta(p.fields, p.Meta) }

// eventResult is the hub's answer, passed on unread, with the _meta of whichever side
// sends it on.
type eventResult struct {
	sdk.ResultBase
	fields map[string]json.RawMessage
}

func (r *eventResult) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &r.fields); err != nil {
		return err
	}
	delete(r.fields, "_meta")
	return nil
}

func (r *eventResult) MarshalJSON() ([]byte, error) { return withMeta(r.fields, r.Meta) }

func withMeta(fields map[string]json.RawMessage, meta sdk.Meta) ([]byte, error) {
	out := make(map[string]json.RawMessage, len(fields)+1)
	for k, v := range fields {
		out[k] = v
	}
	if len(meta) > 0 {
		b, err := json.Marshal(meta)
		if err != nil {
			return nil, err
		}
		out["_meta"] = b
	}
	return json.Marshal(out)
}

// sendsEvents readies a client to call the hub's events/* methods.
func sendsEvents(c *sdk.Client) error {
	for _, method := range eventMethods {
		if err := sdk.AddSendingCustomMethod[*eventParams, *eventResult](c, method); err != nil {
			return err
		}
	}
	return nil
}

// hubOffersEvents reports whether the hub, as up found it, offers the events extension.
func hubOffersEvents(up *sdk.ClientSession) bool {
	init := up.InitializeResult()
	if init == nil || init.Capabilities == nil {
		return false
	}
	_, ok := init.Capabilities.Extensions[hubmcp.EventsExtension]
	return ok
}

// passEvents serves events/* on s by calling the hub through up. A refusal reaches the
// assistant with the hub's code and words.
func passEvents(s *sdk.Server, up *sdk.ClientSession) error {
	s.AddReceivingMiddleware(hubmcp.EventsGate())
	for _, method := range eventMethods {
		err := sdk.AddReceivingCustomMethod(s, method,
			func(ctx context.Context, _ *sdk.ServerSession, in *eventParams) (*eventResult, error) {
				// A request may come with no params; the hub says what's missing.
				out := &eventParams{fields: map[string]json.RawMessage{}}
				if in != nil && in.fields != nil {
					out.fields = in.fields
				}
				return sdk.CallCustomMethod[*eventParams, *eventResult](ctx, up, method, out)
			})
		if err != nil {
			return err
		}
	}
	return nil
}

// nameEvent adds the Mcp-Name header the hub requires of an events/poll on HTTP: the
// event the request names. The library adds it only for tools, resources and prompts.
func nameEvent(r *http.Request) error {
	if r.Header.Get("Mcp-Method") != "events/poll" || r.Body == nil {
		return nil
	}
	body, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	// Keys are matched exactly, as the hub matches them.
	var msg map[string]json.RawMessage
	var params map[string]json.RawMessage
	var name string
	if json.Unmarshal(body, &msg) == nil && json.Unmarshal(msg["params"], &params) == nil &&
		json.Unmarshal(params["name"], &name) == nil {
		r.Header.Set("Mcp-Name", headerValue(name))
	}
	return nil
}

// headerValue is a name as a header carries it: as it is, or as =?base64?…?= when it has
// characters a header can't carry, spaces at either end, or the look of that form itself.
func headerValue(s string) string {
	wrapped := strings.HasPrefix(s, "=?base64?") && strings.HasSuffix(s, "?=")
	plain := !wrapped && !strings.HasPrefix(s, " ") && !strings.HasSuffix(s, " ")
	for _, c := range s {
		plain = plain && c >= 0x20 && c <= 0x7e // a tab is below 0x20
	}
	if plain {
		return s
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}
