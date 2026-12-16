package mcp

// What stands in front of the tools: refusals worded for developers, the DNS-rebinding
// guard, and deadlines long enough for waits.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

const (
	unknownKeyText = "this hub doesn't know that key. Check the key the agent sends; " +
		"to replace a lost or leaked one, run on the hub's machine: hitokoma key"
	noKeyText = "send the hub's key as an Authorization: Bearer header. On the hub's machine " +
		"no key is needed: connect with `hitokoma mcp`. For a new key (the old one stops " +
		"working), run: hitokoma key"
	endedAccessText = "this app's access to the hub expired or was revoked: renew it with its refresh " +
		"token, or sign in to the hub again"
)

// explainRefusals rewrites the SDK's 401s so every MCP client can tell a developer why their
// agent was turned away. The SDK answers in plain text ("invalid token"), which clients on
// MCP 2 hide behind "Server returned an error response"; they do show a JSON-RPC error in
// the body. So a 401 becomes a JSON-RPC error saying what to do, with a WWW-Authenticate
// challenge as RFC 6750 asks: "invalid_token" for a key the hub doesn't know, bare when
// there was no key. When the hub offers OAuth sign-in, metadata is where a client finds out
// how (RFC 9728), and the challenge names it; it's "" otherwise.
func explainRefusals(metadata string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		sentKey := strings.HasPrefix(strings.ToLower(auth), "bearer ")
		sentToken := sentKey && strings.HasPrefix(strings.TrimSpace(auth[len("bearer "):]), store.OAuthAccessPrefix)
		next.ServeHTTP(&refusalWriter{ResponseWriter: w, sentKey: sentKey, sentToken: sentToken, metadata: metadata}, r)
	})
}

// refusalWriter rewrites a 401 as it's written. It keeps Flush and Unwrap so streaming MCP
// responses still work through it.
type refusalWriter struct {
	http.ResponseWriter
	sentKey   bool // the request had a bearer key, so a 401 means the hub doesn't know it
	sentToken bool // and it was an app's access token rather than the hub's key
	metadata  string
	refused   bool
}

func (w *refusalWriter) WriteHeader(code int) {
	if code == http.StatusUnauthorized {
		w.refused = true
		challenge := `Bearer realm="hitokoma"`
		if w.metadata != "" {
			challenge += `, resource_metadata="` + w.metadata + `"`
		}
		switch {
		case w.sentToken:
			challenge += `, error="invalid_token", error_description="this app's access expired or was revoked"`
		case w.sentKey:
			challenge += `, error="invalid_token", error_description="this hub doesn't know that key"`
		}
		w.Header().Set("WWW-Authenticate", challenge)
		w.Header().Set("Content-Type", "application/json")
	}
	w.ResponseWriter.WriteHeader(code)
}

// Write replaces the SDK's line of text with the JSON-RPC error. The id is null: the hub
// turned the request away before reading it.
func (w *refusalWriter) Write(p []byte) (int, error) {
	if !w.refused {
		return w.ResponseWriter.Write(p)
	}
	text := noKeyText
	switch {
	case w.sentToken:
		text = endedAccessText
	case w.sentKey:
		text = unknownKeyText
	}
	// Not escaped for HTML, so an apostrophe reads as itself in a client's error message.
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{
		"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32001, "message": text},
	}); err != nil {
		return 0, err
	}
	if _, err := w.ResponseWriter.Write(body.Bytes()); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *refusalWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *refusalWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// rebindingGuard stops DNS rebinding the way the MCP SDK does, and lets one more name
// through: the hub's own public host. A request that arrived on a loopback address must
// name localhost or the hub, as a proxy on the same machine does. Other listeners aren't
// checked, because agents reach the hub there by internal names. A rebound browser has no
// key, so the key check stops it first; this stays as the spec's second line.
func rebindingGuard(publicHost string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if local != nil && isLoopback(local.String()) && !isLoopback(r.Host) &&
			!strings.EqualFold(r.Host, publicHost) {
			http.Error(w, fmt.Sprintf("Forbidden: this hub answers as %q, not %q. Behind a proxy, "+
				"set -public-url to the address agents use.", publicHost, r.Host), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopback reports whether a host, with or without a port, is localhost or a loopback
// address. It matches the SDK's own check, so names other than the hub's are judged the
// same as before.
func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = strings.Trim(addr, "[]")
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// holdOpen lets an MCP call that waits for messages outlive the server's read and write
// timeouts (30 s and 60 s). Tool handlers never see the response writer, so it's set for
// every MCP request, before the SDK reads the body.
func holdOpen(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		t := time.Now().Add(pages.MaxWait + 20*time.Second)
		_ = rc.SetReadDeadline(t)
		_ = rc.SetWriteDeadline(t)
		next.ServeHTTP(w, r)
	})
}
