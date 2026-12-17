package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// An app's sign-in, as ChatGPT, Claude.ai or Grok Bot does it, against a hub at an https
// address: discover, register, the owner allows, trade the code, call /mcp.

const oauthHost = "hub.example"

type oauthHub struct {
	*testHub
	session *http.Cookie
}

func newOAuthHub(t *testing.T) *oauthHub {
	t.Helper()
	hub := testutil.New(t)
	hub.Pages.PublicURL = "https://" + oauthHost
	th := &testHub{Hub: hub, logs: &logBuffer{}}
	th.h = New(Options{Log: slog.New(slog.NewJSONHandler(th.logs, nil)), Pages: hub.Pages, Kit: hub.Kit,
		PublicURL: "https://" + oauthHost})
	link, err := hub.Store.NewSignInLink(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	session, err := hub.Store.SignIn(t.Context(), link, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return &oauthHub{testHub: th, session: &http.Cookie{Name: "__Host-hitokoma", Value: session}} //nolint:gosec
}

func (h *oauthHub) get(t *testing.T, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return h.do(t, req{path: path, host: oauthHost, cookie: cookie})
}

func (h *oauthHub) form(t *testing.T, path string, v url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return h.do(t, req{method: http.MethodPost, path: path, host: oauthHost, cookie: cookie, body: v.Encode(),
		headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}})
}

const chatgpt = "https://chatgpt.com/connector_platform_oauth_redirect"

func (h *oauthHub) register(t *testing.T, name string, redirects ...string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"client_name": name, "redirect_uris": redirects, "token_endpoint_auth_method": "none"})
	rec := h.do(t, req{method: http.MethodPost, path: "/oauth/register", host: oauthHost, body: string(body),
		headers: map[string]string{"Content-Type": "application/json"}})
	var out map[string]any
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &out) != nil ||
		out["token_endpoint_auth_method"] != "none" {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	return out["client_id"].(string)
}

func challengeOf(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

var requestField = regexp.MustCompile(`name="request" value="([^"]+)"`)
var answerLink = regexp.MustCompile(`href="(https://chatgpt\.com/[^"]+)"`)

// allow shows the Allow screen and presses decision, returning the callback the app gets.
func (h *oauthHub) allow(t *testing.T, clientID, verifier, decision string) url.Values {
	t.Helper()
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {chatgpt}, "state": {"st-1"},
		"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"}, "resource": {"https://" + oauthHost + "/mcp"}}
	screen := h.get(t, "/oauth/authorize?"+q.Encode(), h.session)
	m := requestField.FindStringSubmatch(screen.Body.String())
	if screen.Code != http.StatusOK || m == nil {
		t.Fatalf("Allow screen: %d %s", screen.Code, screen.Body)
	}
	if coop := screen.Header().Get("Cross-Origin-Opener-Policy"); coop != "unsafe-none" {
		t.Errorf("the Allow screen cuts the app's window off: COOP %q", coop)
	}
	done := h.form(t, "/oauth/authorize", url.Values{"request": {html.UnescapeString(m[1])}, "decision": {decision}}, h.session)
	if done.Code != http.StatusOK || done.Header().Get("Location") != "" {
		t.Fatalf("decision: %d, Location %q", done.Code, done.Header().Get("Location"))
	}
	link := answerLink.FindStringSubmatch(done.Body.String())
	if link == nil {
		t.Fatalf("no link back to the app: %s", done.Body)
	}
	u, err := url.Parse(html.UnescapeString(link[1]))
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func (h *oauthHub) token(t *testing.T, v url.Values) (int, map[string]any) {
	t.Helper()
	rec := h.form(t, "/oauth/token", v, nil)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("a token answer may be cached: %q", rec.Header().Get("Cache-Control"))
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// mcpStatus calls /mcp's initialize with a bearer credential.
func (h *oauthHub) mcpStatus(t *testing.T, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	headers := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
	if bearer != "" {
		headers["Authorization"] = "Bearer " + bearer
	}
	return h.do(t, req{method: http.MethodPost, path: "/mcp", host: oauthHost, headers: headers,
		body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`})
}

func TestAnAppSignsInAndUsesMCP(t *testing.T) {
	h := newOAuthHub(t)

	// Discovery: where to sign in, from /mcp's own 401.
	refused := h.mcpStatus(t, "")
	want := `resource_metadata="https://hub.example/.well-known/oauth-protected-resource/mcp"`
	if refused.Code != http.StatusUnauthorized || !strings.Contains(refused.Header().Get("WWW-Authenticate"), want) {
		t.Fatalf("/mcp without a credential: %d, challenge %q", refused.Code, refused.Header().Get("WWW-Authenticate"))
	}
	var prm map[string]any
	_ = json.Unmarshal(h.get(t, "/.well-known/oauth-protected-resource/mcp", nil).Body.Bytes(), &prm)
	if prm["resource"] != "https://hub.example/mcp" || prm["authorization_servers"].([]any)[0] != "https://hub.example" {
		t.Errorf("protected resource metadata: %v", prm)
	}
	var meta map[string]any
	_ = json.Unmarshal(h.get(t, "/.well-known/oauth-authorization-server", nil).Body.Bytes(), &meta)
	if meta["issuer"] != "https://hub.example" || meta["code_challenge_methods_supported"].([]any)[0] != "S256" ||
		meta["authorization_response_iss_parameter_supported"] != true || meta["registration_endpoint"] == nil {
		t.Errorf("authorization server metadata: %v", meta)
	}

	client := h.register(t, "ChatGPT", chatgpt)
	verifier := "a-verifier-long-enough-for-pkce-0123456789abcdefghijk"
	answer := h.allow(t, client, verifier, "allow")
	if answer.Get("state") != "st-1" || answer.Get("iss") != "https://hub.example" || answer.Get("code") == "" {
		t.Fatalf("the app's callback: %v", answer)
	}
	code := answer.Get("code")
	exchange := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client},
		"redirect_uri": {chatgpt}, "code_verifier": {verifier}, "resource": {"https://hub.example/mcp"}}

	// A wrong verifier is refused and doesn't spend the code.
	wrong := url.Values{}
	for k, v := range exchange {
		wrong[k] = v
	}
	wrong.Set("code_verifier", "not-the-verifier-0123456789abcdefghijklmnopqrstuv")
	if status, out := h.token(t, wrong); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Errorf("a wrong verifier: %d %v", status, out)
	}
	status, tokens := h.token(t, exchange)
	if status != http.StatusOK || tokens["token_type"] != "Bearer" {
		t.Fatalf("the code's trade: %d %v", status, tokens)
	}
	access := tokens["access_token"].(string)
	if rec := h.mcpStatus(t, access); rec.Code != http.StatusOK {
		t.Fatalf("/mcp with the app's token: %d %s", rec.Code, rec.Body)
	}
	if rec := h.mcpStatus(t, h.Key); rec.Code != http.StatusOK {
		t.Errorf("the hub's key stopped working: %d", rec.Code)
	}

	// Renewing uses the refresh token up; a second use of it ends the app's access.
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens["refresh_token"].(string)}, "client_id": {client}}
	status, renewed := h.token(t, refresh)
	if status != http.StatusOK || renewed["access_token"] == access {
		t.Fatalf("refresh: %d %v", status, renewed)
	}
	if rec := h.mcpStatus(t, renewed["access_token"].(string)); rec.Code != http.StatusOK {
		t.Fatalf("/mcp with the renewed token: %d", rec.Code)
	}
	if status, out := h.token(t, refresh); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Errorf("a used refresh token: %d %v", status, out)
	}
	ended := h.mcpStatus(t, renewed["access_token"].(string))
	if ended.Code != http.StatusUnauthorized || !strings.Contains(ended.Header().Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Errorf("after a stolen refresh token was used twice, the app still works: %d %q", ended.Code, ended.Header().Get("WWW-Authenticate"))
	}
}

func TestACodeWorksOnce(t *testing.T) {
	h := newOAuthHub(t)
	client := h.register(t, "Claude", chatgpt)
	verifier := "another-verifier-long-enough-for-pkce-0123456789abcd"
	code := h.allow(t, client, verifier, "allow").Get("code")
	v := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client},
		"redirect_uri": {chatgpt}, "code_verifier": {verifier}}
	status, tokens := h.token(t, v)
	if status != http.StatusOK {
		t.Fatalf("first trade: %d %v", status, tokens)
	}
	if status, out := h.token(t, v); status != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Errorf("second trade: %d %v", status, out)
	}
	// The second trade may be a thief's: the first's tokens stop too.
	if rec := h.mcpStatus(t, tokens["access_token"].(string)); rec.Code != http.StatusUnauthorized {
		t.Errorf("a code used twice left its tokens working: %d", rec.Code)
	}
}

func TestDenyOnlyOffersALinkBack(t *testing.T) {
	h := newOAuthHub(t)
	client := h.register(t, "Grok Bot", chatgpt)
	answer := h.allow(t, client, "verifier-for-deny-0123456789abcdefghijklmnopqrstuvw", "deny")
	if answer.Get("error") != "access_denied" || answer.Get("code") != "" || answer.Get("state") != "st-1" {
		t.Errorf("deny's link: %v", answer)
	}
}

func TestTheAllowScreenRefuses(t *testing.T) {
	h := newOAuthHub(t)
	client := h.register(t, "ChatGPT", chatgpt)
	base := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {chatgpt},
		"code_challenge": {challengeOf("v")}, "code_challenge_method": {"S256"}}
	cases := map[string]func(url.Values){
		"a tampered client id":            func(q url.Values) { q.Set("client_id", client+"x") },
		"an address it didn't register":   func(q url.Values) { q.Set("redirect_uri", "https://attacker.example/cb") },
		"no PKCE":                         func(q url.Values) { q.Del("code_challenge") },
		"PKCE without S256":               func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"another resource":                func(q url.Values) { q.Set("resource", "https://other.example/mcp") },
		"a response type other than code": func(q url.Values) { q.Set("response_type", "token") },
	}
	for name, change := range cases {
		q := url.Values{}
		for k, v := range base {
			q[k] = v
		}
		change(q)
		rec := h.get(t, "/oauth/authorize?"+q.Encode(), h.session)
		if rec.Code != http.StatusBadRequest || rec.Header().Get("Location") != "" || strings.Contains(rec.Body.String(), `name="request"`) {
			t.Errorf("%s: %d, Location %q", name, rec.Code, rec.Header().Get("Location"))
		}
	}
	// Signed out, the screen says how to sign in, and offers nothing to press.
	rec := h.get(t, "/oauth/authorize?"+base.Encode(), nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hitokoma login") || strings.Contains(rec.Body.String(), `name="request"`) {
		t.Errorf("signed out: %d %s", rec.Code, rec.Body)
	}
	// With the command the hub was told, for one the usual command doesn't reach.
	from := "npx -y hitokoma@1.2.3 login"
	npx := &oauthHub{testHub: h.with(New(Options{Log: slog.New(slog.DiscardHandler), Pages: h.Pages, Kit: h.Kit,
		PublicURL: "https://" + oauthHost, LoginCommand: from}))}
	if body := npx.get(t, "/oauth/authorize?"+base.Encode(), nil).Body.String(); !strings.Contains(body, ">"+from+"</code>") {
		t.Errorf("signed out of a hub from npx: %s", body)
	}
	// A request signed for one session can't be pressed in another.
	m := requestField.FindStringSubmatch(h.get(t, "/oauth/authorize?"+base.Encode(), h.session).Body.String())
	link, _ := h.Store.NewSignInLink(t.Context(), time.Minute)
	other, _ := h.Store.SignIn(t.Context(), link, time.Hour)
	rec = h.form(t, "/oauth/authorize", url.Values{"request": {html.UnescapeString(m[1])}, "decision": {"allow"}},
		&http.Cookie{Name: "__Host-hitokoma", Value: other}) //nolint:gosec
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "code=") {
		t.Errorf("another session's request: %d", rec.Code)
	}
}

func TestRegistrationRefuses(t *testing.T) {
	h := newOAuthHub(t)
	for name, body := range map[string]string{ //nolint:gosec // registration bodies, not credentials
		"no redirect":        `{"client_name":"x","redirect_uris":[]}`,
		"plain http":         `{"client_name":"x","redirect_uris":["http://chatgpt.com/cb"]}`,
		"a fragment":         `{"client_name":"x","redirect_uris":["https://chatgpt.com/cb#x"]}`,
		"a user":             `{"client_name":"x","redirect_uris":["https://u@chatgpt.com/cb"]}`,
		"a client secret":    `{"client_name":"x","redirect_uris":["https://chatgpt.com/cb"],"token_endpoint_auth_method":"client_secret_basic"}`,
		"too big":            `{"client_name":"` + strings.Repeat("x", 5000) + `","redirect_uris":["https://chatgpt.com/cb"]}`,
		"a two-line name":    `{"client_name":"a\nb","redirect_uris":["https://chatgpt.com/cb"]}`,
		"an unknown grant":   `{"client_name":"x","redirect_uris":["https://chatgpt.com/cb"],"grant_types":["password"]}`,
		"not JSON":           `client_name=x`,
		"too many addresses": `{"redirect_uris":["https://a.example/1","https://a.example/2","https://a.example/3","https://a.example/4","https://a.example/5","https://a.example/6"]}`,
	} {
		rec := h.do(t, req{method: http.MethodPost, path: "/oauth/register", host: oauthHost, body: body,
			headers: map[string]string{"Content-Type": "application/json"}})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// An app on this machine registers plain http on localhost, and may come back on another port.
	local := h.register(t, "Claude Code", "http://localhost:1234/callback")
	q := url.Values{"response_type": {"code"}, "client_id": {local}, "redirect_uri": {"http://localhost:5678/callback"},
		"code_challenge": {challengeOf("v")}, "code_challenge_method": {"S256"}}
	if rec := h.get(t, "/oauth/authorize?"+q.Encode(), h.session); rec.Code != http.StatusOK {
		t.Errorf("a local app back on another port: %d", rec.Code)
	}
}

// Without an https address there's no sign-in: nothing under /.well-known, and /mcp's
// challenge stays as it was.
func TestNoSignInOverPlainHTTP(t *testing.T) {
	th := newHub(t)
	if rec := th.asOwner(t, "/.well-known/oauth-authorization-server"); rec.Code != http.StatusNotFound {
		t.Errorf("metadata over http: %d", rec.Code)
	}
	if rec := th.do(t, req{method: http.MethodPost, path: "/oauth/token"}); rec.Code == http.StatusOK {
		t.Errorf("token over http: %d", rec.Code)
	}
}

// The log never carries a code or a token.
func TestTheSignInLeavesNoSecretInTheLog(t *testing.T) {
	h := newOAuthHub(t)
	client := h.register(t, "ChatGPT", chatgpt)
	verifier := "log-verifier-long-enough-for-pkce-0123456789abcdefgh"
	code := h.allow(t, client, verifier, "allow").Get("code")
	_, tokens := h.token(t, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client},
		"redirect_uri": {chatgpt}, "code_verifier": {verifier}})
	logs := h.logs.String()
	for _, secret := range []string{code, verifier, tokens["access_token"].(string), tokens["refresh_token"].(string)} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log carries a secret: %s", secret[:8])
		}
	}
}

// connect signs an app in, as TestAnAppSignsInAndUsesMCP does, and returns its tokens.
func (h *oauthHub) connect(t *testing.T, name string) (client string, tokens map[string]any) {
	t.Helper()
	client = h.register(t, name, chatgpt)
	verifier := "a-verifier-long-enough-for-pkce-0123456789abcdefghijk"
	code := h.allow(t, client, verifier, "allow").Get("code")
	status, tokens := h.token(t, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {client},
		"redirect_uri": {chatgpt}, "code_verifier": {verifier}})
	if status != http.StatusOK {
		t.Fatalf("connect %s: %d %v", name, status, tokens)
	}
	return client, tokens
}

func TestTheOwnerRevokesAnApp(t *testing.T) {
	h := newOAuthHub(t)
	client, tokens := h.connect(t, "ChatGPT")
	_, other := h.connect(t, "Claude")

	home := h.get(t, "/", h.session).Body.String()
	grants, err := h.Store.Grants(t.Context())
	if err != nil || len(grants) != 2 {
		t.Fatalf("grants: %v %v", grants, err)
	}
	var id string
	for _, g := range grants {
		if g.ClientName == "ChatGPT" {
			id = g.ID
		}
	}
	if !strings.Contains(home, "Connected apps") || !strings.Contains(home, `data-id="`+id+`"`) ||
		!strings.Contains(home, "signs in through chatgpt.com") {
		t.Fatalf("the home screen doesn't list the app: %s", home)
	}

	revoke := func(cookie *http.Cookie, id string) int {
		return h.do(t, req{method: http.MethodPost, path: "/apps/revoke", host: oauthHost, cookie: cookie,
			body: `{"id":"` + id + `"}`, headers: map[string]string{"Content-Type": "application/json"}}).Code
	}
	if code := revoke(nil, id); code != http.StatusUnauthorized {
		t.Errorf("a revoke without signing in: %d", code)
	}
	if code := revoke(h.session, id); code != http.StatusNoContent {
		t.Fatalf("revoke: %d", code)
	}
	ended := h.mcpStatus(t, tokens["access_token"].(string))
	if ended.Code != http.StatusUnauthorized || !strings.Contains(ended.Header().Get("WWW-Authenticate"), `error="invalid_token"`) {
		t.Errorf("a revoked app still reaches /mcp: %d %q", ended.Code, ended.Header().Get("WWW-Authenticate"))
	}
	if status, out := h.token(t, url.Values{"grant_type": {"refresh_token"},
		"refresh_token": {tokens["refresh_token"].(string)}, "client_id": {client}}); status != http.StatusBadRequest ||
		out["error"] != "invalid_grant" {
		t.Errorf("a revoked app renewed its access: %d %v", status, out)
	}
	if rec := h.mcpStatus(t, other["access_token"].(string)); rec.Code != http.StatusOK {
		t.Errorf("revoking one app ended another's access: %d", rec.Code)
	}
	if code := revoke(h.session, id); code != http.StatusNotFound {
		t.Errorf("revoking it again: %d", code)
	}
	if home := h.get(t, "/", h.session).Body.String(); strings.Contains(home, `data-id="`+id+`"`) {
		t.Error("the home screen still lists the revoked app")
	}
}

// Once the app and its address are known, a sign-in the hub refuses also offers the way
// back, carrying the error, so the app hears why. Two resource values are refused.
func TestARefusedSignInOffersTheWayBack(t *testing.T) {
	h := newOAuthHub(t)
	client := h.register(t, "ChatGPT", chatgpt)
	base := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {chatgpt}, "state": {"st-1"},
		"code_challenge": {challengeOf("a-verifier-long-enough-for-pkce-0123456789abcdefghijk")}, "code_challenge_method": {"S256"}}
	for name, c := range map[string]struct {
		change func(url.Values)
		code   string
	}{
		"a token, not a code": {func(q url.Values) { q.Set("response_type", "token") }, "unsupported_response_type"},
		"no PKCE":             {func(q url.Values) { q.Del("code_challenge") }, "invalid_request"},
		"another resource":    {func(q url.Values) { q.Set("resource", "https://other.example/mcp") }, "invalid_target"},
		"two resources": {func(q url.Values) {
			q["resource"] = []string{"https://hub.example/mcp", "https://other.example/mcp"}
		}, "invalid_target"},
	} {
		q := url.Values{}
		for k, v := range base {
			q[k] = v
		}
		c.change(q)
		rec := h.get(t, "/oauth/authorize?"+q.Encode(), h.session)
		link := answerLink.FindStringSubmatch(rec.Body.String())
		if rec.Code != http.StatusBadRequest || link == nil || strings.Contains(rec.Body.String(), `name="request"`) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
			continue
		}
		back, _ := url.Parse(html.UnescapeString(link[1]))
		if back.Query().Get("error") != c.code || back.Query().Get("state") != "st-1" || back.Query().Get("iss") != "https://hub.example" {
			t.Errorf("%s: the way back is %s", name, back)
		}
	}

	status, out := h.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"hkr_x"}, "client_id": {client},
		"resource": {"https://hub.example/mcp", "https://other.example/mcp"}})
	if status != http.StatusBadRequest || out["error"] != "invalid_target" {
		t.Errorf("a token request for two resources: %d %v", status, out)
	}
}

// An app on this machine may come back on another port, and nothing else may differ: not
// even an escaped slash.
func TestALocalAppMayChangeOnlyItsPort(t *testing.T) {
	h := newOAuthHub(t)
	client := h.register(t, "Local", "http://127.0.0.1:1234/callback/a")
	try := func(redirect string) int {
		q := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirect},
			"code_challenge": {challengeOf("a-verifier-long-enough-for-pkce-0123456789abcdefghijk")}, "code_challenge_method": {"S256"}}
		return h.get(t, "/oauth/authorize?"+q.Encode(), h.session).Code
	}
	if code := try("http://127.0.0.1:5555/callback/a"); code != http.StatusOK {
		t.Errorf("another port: %d", code)
	}
	for _, bad := range []string{"http://127.0.0.1:5555/callback%2Fa", "http://127.0.0.1:5555/callback/b", "http://localhost:5555/callback/a"} {
		if code := try(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
}
