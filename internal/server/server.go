// Package server wires Hitokoma's HTTP routes. There are three families, and each takes
// one kind of credential and no other:
//
//   - the owner's screens and what they fetch (/, /p/…, /frame/p/…): the owner's session;
//   - a shared page and what it fetches (/s/…, /shared/…, /frame/s/…): the cookie for
//     that page's link;
//   - agents (/api/v1/…, /mcp): the hub's key, or at /mcp an app's access token from the
//     owner's Allow (oauth.go), which the sign-in routes under /oauth/ hand out.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/guide"
	"github.com/hitokoma-dev/hitokoma/internal/kit"
	"github.com/hitokoma-dev/hitokoma/internal/mcp"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/ui"
	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// Options configures the handler.
type Options struct {
	Log   *slog.Logger
	Pages *pages.Service
	// Kit serves the page kit; nil when it wasn't built, and then pages can't be made.
	Kit *kit.Kit
	// PublicURL is the one address browsers reach the hub at.
	PublicURL string
	// MCPCommand is the command an assistant runs to reach this hub's tools, as the empty
	// home shows it after "claude mcp add -s user hitokoma --" and "codex mcp add hitokoma
	// --": it names this program as PATH finds it, and the data folder if it isn't the
	// usual one. Empty, the home shows the command for a hub installed as usual.
	MCPCommand string
	// SetupCommand connects the assistants on the hub's machine. Empty for a hub in a
	// container, which can't reach them: the home shows the commands above alone.
	SetupCommand string
	// LoginCommand is what the sign-in screens tell the owner to run. Anyone who reaches the
	// hub sees it. Empty, it's "hitokoma login".
	LoginCommand string
}

type server struct {
	Options
	public *url.URL
	// secure says the public URL is https: cookies are then marked Secure and named with
	// the __Host- prefix, which browsers honour only over https.
	secure bool
	guides guide.Guides
	tmpl   *template.Template
	build  string // names the static files by their content
	oauth  oauthState
}

// New returns Hitokoma's HTTP handler.
func New(o Options) http.Handler {
	s := &server{Options: o, build: ui.Build()}
	if o.Log == nil {
		s.Log = slog.Default()
	}
	if s.LoginCommand == "" {
		s.LoginCommand = "hitokoma login"
	}
	s.public, _ = url.Parse(o.PublicURL)
	if s.public == nil {
		s.public = &url.URL{}
	}
	s.secure = s.public.Scheme == "https"
	s.tmpl = ui.Templates(template.FuncMap{
		"static": s.staticURL,
		"login":  func() string { return s.LoginCommand },
		"ago":    func(t time.Time) string { return ago(t, time.Now()) },
		"exact":  func(t time.Time) string { return t.UTC().Format("Jan 2, 15:04 UTC") },
		"iso":    func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
	})
	var specs []string
	if o.Kit != nil {
		for spec := range o.Kit.Exports() {
			specs = append(specs, spec)
		}
		sort.Strings(specs)
	}
	s.guides = guide.Load(specs)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health)
	mux.Handle("GET /static/", s.static())
	if o.Kit != nil {
		// Public, and with no check of the name it was reached by: sealed frames have no
		// origin, and fetch the kit from the public URL written into their import map.
		mux.Handle("GET /kit/"+kit.Version+"/", o.Kit.Handler())
	}

	// Agents: the hub's key. They may reach the hub by an internal name, so the name isn't
	// checked here; /mcp has its own guard.
	mux.Handle("/mcp", mcp.Handler(o.Pages, s.guides, s.Log))
	mux.Handle("GET /api/v1/guide", s.agent(s.getGuide))
	mux.Handle("POST /api/v1/pages", s.agent(s.createPage))
	mux.Handle("GET /api/v1/pages", s.agent(s.listPages))
	mux.Handle("GET /api/v1/pages/{name}", s.agent(s.getPage))
	mux.Handle("GET /api/v1/pages/{name}/view", s.agent(s.viewPage))
	mux.Handle("PATCH /api/v1/pages/{name}", s.agent(s.updatePage))
	mux.Handle("PUT /api/v1/pages/{name}/data", s.agent(s.pushData))
	mux.Handle("POST /api/v1/pages/{name}/messages/collect", s.agent(s.collectMessages))
	mux.Handle("POST /api/v1/messages/{id}/reply", s.agent(s.replyToMessage))
	// Anything else under /api/ is unknown, in JSON: it never falls through to a screen.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "there's no such route in this hub's API")
	})

	// The owner: a session.
	mux.Handle("GET /{$}", s.screen(s.home))
	mux.Handle("GET /p/{name}", s.screen(s.pageScreen))
	mux.Handle("GET /p/{name}/data", s.browser(s.ownerData))
	mux.Handle("GET /p/{name}/events", s.browser(s.ownerEvents))
	mux.Handle("POST /p/{name}/delete", s.browser(s.deletePage))
	mux.Handle("GET /p/{name}/share", s.browser(s.getShare))
	mux.Handle("POST /p/{name}/share", s.browser(s.setShare))
	mux.Handle("GET /p/{name}/messages", s.browser(s.ownerChat))
	mux.Handle("POST /p/{name}/messages", s.browser(s.ownerSend))
	mux.Handle("POST /p/{name}/state", s.browser(s.ownerState))
	mux.Handle("GET /frame/p/{name}", s.browser(s.ownerFrame))
	mux.Handle("GET /signin", s.screen(s.signInScreen))
	mux.Handle("POST /signin", s.screen(s.signIn))
	mux.Handle("POST /signout", s.screen(s.signOut))
	// Always there: a hub restarted without its https address can still end an app's access.
	mux.Handle("POST /apps/revoke", s.browser(s.revokeApp))
	mux.Handle("/", s.screen(s.notFound))

	// Apps that sign in to /mcp (oauth.go), when the hub has an https address.
	s.addOAuthRoutes(mux)

	// A visitor with a page's link: that page's cookie (share.go).
	mux.Handle("GET /s/{name}", s.shared(s.sharedScreen))
	mux.Handle("POST /s/{name}", s.browser(s.openShared))
	mux.Handle("GET /shared/{name}/data", s.browser(s.sharedData))
	mux.Handle("GET /shared/{name}/events", s.browser(s.sharedEvents))
	mux.Handle("GET /frame/s/{name}", s.browser(s.sharedFrame))

	// Browsers may send state-changing requests only from the hub's own origin. Agents and
	// assistants don't send browser headers, so they pass.
	h := http.NewCrossOriginProtection().Handler(mux)
	return guard(s.Log, h)
}

// guard logs each request and turns a handler's panic into a 500, logged with its route. The
// request log is outside, so it gives the router's route to the panic's line too.
func guard(log *slog.Logger, h http.Handler) http.Handler {
	return logRequests(log, recoverPanics(log, h))
}

// browser guards a route that browsers use: it answers only under the hub's public name.
// The sealed frame's rules name that address, so pages work nowhere else, and a browser
// tricked into reaching the hub by another name (DNS rebinding) gets nothing.
//
// It never redirects to the right name: behind a proxy that rewrites the name, that would
// go round for ever, where an answer saying what to fix ends it. The one exception is this
// machine's two names for itself, where a developer who typed localhost for 127.0.0.1
// would otherwise hit a wall. (No address carries a secret: a sign-in link's token and a
// share link's are after the #, which a browser keeps to itself and carries over a
// redirect.)
func (s *server) browser(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.public.Host == "" || strings.EqualFold(r.Host, s.public.Host) {
			next(w, r)
			return
		}
		if sameMachine(r.Host, s.public.Host) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			target := url.URL{Scheme: s.public.Scheme, Host: s.public.Host, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
			// Not an open redirect: scheme and host always come from the configured public URL.
			http.Redirect(w, r, target.String(), http.StatusTemporaryRedirect) //nolint:gosec
			return
		}
		http.Error(w, fmt.Sprintf("This hub answers as %s, not %s.\n\nIf a proxy or tunnel sits in front of it, "+
			"start the hub with -public-url set to the https address people open, and have the proxy pass "+
			"that Host header through.\n", s.public.Host, r.Host), http.StatusMisdirectedRequest)
	})
}

// sameMachine reports whether two hosts are this machine under its two names, localhost
// and a loopback address, on the same port.
func sameMachine(a, b string) bool {
	ah, ap, errA := net.SplitHostPort(a)
	bh, bp, errB := net.SplitHostPort(b)
	return errA == nil && errB == nil && ap == bp && config.IsLoopback(ah) && config.IsLoopback(bh)
}

// screen is browser for the hub's own screens, with their security headers.
func (s *server) screen(next http.HandlerFunc) http.Handler {
	csp := strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self'",
		"img-src 'self' data:",
		"font-src 'self'",
		"connect-src 'self'",
		"frame-src " + s.PublicURL + "/frame/", // the sealed frame, and nothing else
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
	return s.browser(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		// Cut the link to whoever opened this tab, or page code could reach that window
		// through top.opener.postMessage.
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		next(w, r)
	})
}

func health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version.Version})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// statusWriter records the status code. It keeps Flush and Unwrap so streaming responses
// still work through it.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logRequests records each request by its route and its page's name, never by its whole
// address or anything sent with it.
func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		ctx, quiet := mcp.WithQuietLog(r.Context())
		// The router fills in the route on the request it's given: this one.
		r = r.WithContext(ctx)
		next.ServeHTTP(sw, r)
		attrs := []any{"method", r.Method, "route", route(r), "status", sw.status,
			"duration_ms", time.Since(start).Milliseconds()}
		if name := r.PathValue("name"); name != "" && pages.IsName(name) {
			attrs = append(attrs, "page", name)
		}
		level := slog.LevelInfo
		if quiet() {
			level = slog.LevelDebug
		}
		log.Log(ctx, level, "request", attrs...)
	})
}

// route is the pattern a request matched, such as "GET /p/{name}", which the router fills
// in as it serves. Static and kit files are named by their directory.
func route(r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return "unmatched"
}

func recoverPanics(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				log.Error("panic", "route", route(r), "value", v)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
