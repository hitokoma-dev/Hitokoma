package server

// OAuth sign-in for assistants that run in the cloud (ChatGPT, Claude.ai, Grok Bot). They
// can't start `hitokoma mcp` on the owner's machine, and some can't send a key: so the
// owner adds the hub's /mcp address to the app, the app's sign-in opens this hub's Allow
// screen, and the owner's Allow gives the app tokens for /mcp. It needs an https public
// URL; without one none of these routes exist.
//
// The hub is its own authorization server (RFC 8414) for its one protected resource, /mcp
// (RFC 9728). Apps register themselves (RFC 7591), and nothing is stored for that: the
// client id carries the app's name and redirect addresses, signed with the hub's secret,
// so a stranger can't fill the database by registering. What's stored is what the owner
// allowed, a grant, with its codes and tokens (internal/store/oauth.go).

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// oauthScope is the one scope: everything an agent with the hub's key can do.
const oauthScope = "hitokoma"

const (
	clientIDPrefix   = "hkcl_"
	maxRedirectURIs  = 5
	maxClientName    = 100
	maxRegistration  = 4 << 10  // a registration's body
	maxTokenRequest  = 8 << 10  // a token request's body
	maxAllowDecision = 32 << 10 // the Allow screen's form: the signed request holds the client id and redirect
)

// oauthState is the signing secret, read from the store once.
type oauthState struct {
	mu     sync.Mutex
	secret []byte
}

// addOAuthRoutes adds the sign-in routes when the hub has an https address. They answer
// only under the hub's public name, like the owner's screens.
func (s *server) addOAuthRoutes(mux *http.ServeMux) {
	if !s.secure {
		return
	}
	resource := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               s.resource(),
		AuthorizationServers:   []string{s.PublicURL},
		ScopesSupported:        []string{oauthScope},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "Hitokoma",
	})
	// The address with the resource's path is the one RFC 9728 gives; some clients ask at
	// the root.
	mux.Handle("GET /.well-known/oauth-protected-resource/mcp", s.browser(resource.ServeHTTP))
	mux.Handle("GET /.well-known/oauth-protected-resource", s.browser(resource.ServeHTTP))
	mux.Handle("GET /.well-known/oauth-authorization-server", s.browser(s.oauthMetadata))
	mux.Handle("POST /oauth/register", s.browser(s.oauthRegister))
	mux.Handle("GET /oauth/authorize", s.screen(s.oauthAuthorize))
	mux.Handle("POST /oauth/authorize", s.screen(s.oauthDecide))
	mux.Handle("POST /oauth/token", s.browser(s.oauthToken))
}

// resource is the address apps' tokens are for, and the only one they work at.
func (s *server) resource() string { return s.PublicURL + "/mcp" }

// oauthMetadata describes this hub as an authorization server (RFC 8414).
func (s *server) oauthMetadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*") // public, for clients in a browser
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                s.PublicURL,
		"authorization_endpoint":                s.PublicURL + "/oauth/authorize",
		"token_endpoint":                        s.PublicURL + "/oauth/token",
		"registration_endpoint":                 s.PublicURL + "/oauth/register",
		"scopes_supported":                      []string{oauthScope},
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		// The callback carries iss, so an app can tell which server answered (RFC 9207).
		"authorization_response_iss_parameter_supported": true,
	})
}

// oauthClient is a registered app, as its client id carries it.
type oauthClient struct {
	Name         string   `json:"n"`
	RedirectURIs []string `json:"r"`
}

// oauthRegister registers an app (RFC 7591) by signing what it sent into its client id.
func (s *server) oauthRegister(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRegistration)
	var in oauthex.ClientRegistrationMetadata
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "send the registration as a JSON object, under 4 KB")
		return
	}
	if n := len(in.RedirectURIs); n == 0 || n > maxRedirectURIs {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "send one to five redirect_uris")
		return
	}
	for _, u := range in.RedirectURIs {
		if !validRedirect(u) {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri",
				"each redirect URI must be https, or http on this machine (localhost), with no fragment or user")
			return
		}
	}
	if m := in.TokenEndpointAuthMethod; m != "" && m != "none" {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata",
			"this hub gives apps no secret: register with token_endpoint_auth_method none, and use PKCE")
		return
	}
	for _, g := range in.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "grant types: authorization_code and refresh_token")
			return
		}
	}
	for _, t := range in.ResponseTypes {
		if t != "code" {
			oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "the one response type is code")
			return
		}
	}
	name := strings.TrimSpace(in.ClientName)
	if name == "" {
		name = hostOf(in.RedirectURIs[0])
	}
	if utf8.RuneCountInString(name) > maxClientName || strings.ContainsFunc(name, unicode.IsControl) {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "client_name: one line, at most 100 characters")
		return
	}
	id, err := s.signClient(r.Context(), oauthClient{Name: name, RedirectURIs: in.RedirectURIs})
	if err != nil {
		s.Log.Error("register an app", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "try again")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  id,
		"client_id_issued_at":        time.Now().Unix(),
		"client_name":                name,
		"redirect_uris":              in.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// validRedirect reports whether an app may be sent back to u: https anywhere, or plain
// http on this machine for an app that runs here, and never with a fragment or a user.
func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "#") {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && config.IsLoopback(u.Hostname()))
}

// matchRedirect returns the registered redirect URI that sent matches: exactly, except
// that an app on this machine may come back on another port (RFC 8252). An empty sent
// matches when the app registered just one.
func (c oauthClient) matchRedirect(sent string) (string, bool) {
	if sent == "" {
		if len(c.RedirectURIs) == 1 {
			return c.RedirectURIs[0], true
		}
		return "", false
	}
	for _, r := range c.RedirectURIs {
		if r == sent {
			return sent, true
		}
		a, okA := withoutPort(r)
		b, okB := withoutPort(sent)
		if okA && okB && a == b && validRedirect(sent) {
			return sent, true
		}
	}
	return "", false
}

// withoutPort is an http address on this machine as it was written, without its port: the
// rest must match exactly, so /cb%2Fx is not /cb/x.
func withoutPort(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || !config.IsLoopback(u.Hostname()) || u.Port() == "" {
		return "", false
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return strings.Replace(raw, "://"+u.Host, "://"+host, 1), true
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return raw
}

// authRequest is an Allow screen's request, signed into its form rather than stored: the
// app's client id, where to send the answer, the app's state and PKCE challenge, the
// session it was shown to, and when it stops working.
type authRequest struct {
	Client    string `json:"c"`
	Redirect  string `json:"r"`
	State     string `json:"s,omitempty"`
	Challenge string `json:"p"`
	Session   string `json:"h"`
	Expires   int64  `json:"e"`
}

// authorizeScreen is what the Allow screen shows.
type authorizeScreen struct {
	base
	Name, Host string
	Request    string // the signed authRequest the form sends back
	SignedOut  bool
	Allowed    bool   // the app may now go on, at Link
	Denied     bool   // the owner said no; Link tells the app
	Problem    string // the app's sign-in can't go on; Fix says why, and Link tells the app
	Fix        string
	Link       string // the app's callback, with the answer
}

// oneResource reports whether the resource parameters an app sent name this hub's /mcp:
// none, which means it, or one that does. Two never do (RFC 8707).
func oneResource(sent []string, want string) bool {
	switch len(sent) {
	case 0:
		return true
	case 1:
		return sent[0] == "" || oauthex.MatchesResource(sent, want)
	}
	return false
}

// oauthAuthorize shows the Allow screen for an app's sign-in. Anything wrong with the app
// or the address it wants the answer at stays on this screen: the hub never sends the
// owner to an address it can't vouch for.
func (s *server) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	// This screen may be in a window the app opened, which it needs back when the app's
	// own callback page reports in; nothing on it runs a page's code.
	w.Header().Set("Cross-Origin-Opener-Policy", "unsafe-none")
	q := r.URL.Query()
	client, ok := s.openClient(r.Context(), q.Get("client_id"))
	if !ok {
		s.oauthProblem(w, "This app's registration isn't one this hub made",
			"Remove the connector from the app, and add it again with the hub's /mcp address.")
		return
	}
	redirect, ok := client.matchRedirect(q.Get("redirect_uri"))
	if !ok {
		s.oauthProblem(w, "This app asked to be answered at an address it didn't register",
			"Remove the connector from the app, and add it again.")
		return
	}
	screen := authorizeScreen{base: base{Title: "Allow " + client.Name + " · Hitokoma"}, Name: client.Name, Host: hostOf(redirect)}
	// From here the app and its address are known: a refusal also offers the way back, so
	// the app hears why.
	refuse := func(code, problem, fix string) {
		answer := url.Values{"iss": {s.PublicURL}, "error": {code}}
		if st := q.Get("state"); st != "" {
			answer.Set("state", st)
		}
		screen.Problem, screen.Fix, screen.Link = problem, fix, withQuery(redirect, answer)
		s.render(w, http.StatusBadRequest, "authorize", screen)
	}
	switch {
	case q.Get("response_type") != "code":
		refuse("unsupported_response_type", "This app asked for a sign-in this hub doesn't offer",
			"It must ask for a code (response_type=code).")
		return
	case q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256":
		refuse("invalid_request", "This app didn't protect its sign-in", "It must use PKCE with S256, which this hub requires.")
		return
	case !oneResource(q["resource"], s.resource()):
		refuse("invalid_target", "This app asked to sign in to another address", "Its connector must be "+s.resource()+".")
		return
	}
	session := s.sessionTag(r)
	if session == "" {
		screen.SignedOut = true
		s.render(w, http.StatusOK, "authorize", screen)
		return
	}
	screen.SignedIn = true
	req, err := s.signRequest(r.Context(), authRequest{
		Client: q.Get("client_id"), Redirect: redirect, State: q.Get("state"), Challenge: q.Get("code_challenge"),
		Session: session, Expires: time.Now().Add(config.OAuthRequestTTL).Unix(),
	})
	if err != nil {
		s.Log.Error("sign an Allow request", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	screen.Request = req
	s.render(w, http.StatusOK, "authorize", screen)
}

// oauthDecide takes the owner's Allow or Deny. Allow makes the grant and its code, and the
// screen then sends the owner on to the app. Deny only offers a link back: an app anyone
// registered mustn't be able to bounce the owner to an address of its choosing.
func (s *server) oauthDecide(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cross-Origin-Opener-Policy", "unsafe-none")
	session := s.sessionTag(r)
	if session == "" {
		s.signedOut(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAllowDecision)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	req, ok := s.openRequest(r.Context(), r.PostForm.Get("request"))
	if !ok || req.Session != session || time.Now().Unix() > req.Expires {
		s.oauthProblem(w, "This Allow screen has expired",
			"Go back to the app and connect again: an Allow screen works for ten minutes, in the browser it opened in.")
		return
	}
	client, ok := s.openClient(r.Context(), req.Client)
	if !ok {
		s.oauthProblem(w, "This app's registration isn't one this hub made", "Add the connector again from the app.")
		return
	}
	screen := authorizeScreen{
		base: base{Title: client.Name + " · Hitokoma", SignedIn: true}, Name: client.Name, Host: hostOf(req.Redirect),
	}
	answer := url.Values{"iss": {s.PublicURL}}
	if req.State != "" {
		answer.Set("state", req.State)
	}
	if r.PostForm.Get("decision") != "allow" {
		answer.Set("error", "access_denied")
		screen.Denied, screen.Link = true, withQuery(req.Redirect, answer)
		s.render(w, http.StatusOK, "authorize", screen)
		return
	}
	cookie, _ := r.Cookie(s.cookieName()) // there: sessionTag found it
	code, err := s.Pages.Store.Grant(r.Context(), cookie.Value, store.OAuthGrant{
		ClientID: req.Client, ClientName: client.Name, RedirectHost: hostOf(req.Redirect), Resource: s.resource(),
	}, req.Challenge, req.Redirect, config.OAuthCodeTTL)
	if errors.Is(err, store.ErrNotFound) {
		// Signed out while this request was on its way.
		s.signedOut(w)
		return
	}
	if err != nil {
		s.Log.Error("allow an app", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	answer.Set("code", code)
	screen.Allowed, screen.Link = true, withQuery(req.Redirect, answer)
	s.render(w, http.StatusOK, "authorize", screen)
}

// withQuery adds values to an address's query, keeping what it had.
func withQuery(raw string, add url.Values) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	for k, vs := range add {
		q[k] = vs
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *server) oauthProblem(w http.ResponseWriter, heading, line string) {
	s.render(w, http.StatusBadRequest, "notice", notice{
		base: base{Title: "Sign-in · Hitokoma"}, Heading: heading, Lines: []string{line},
	})
}

// oauthToken trades a code, or a refresh token, for tokens.
func (s *server) oauthToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenRequest)
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/x-www-form-urlencoded" {
		oauthError(w, http.StatusBadRequest, "invalid_request", "send the token request as a form (application/x-www-form-urlencoded)")
		return
	}
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "the form couldn't be read")
		return
	}
	f := r.PostForm
	clientID := f.Get("client_id")
	if _, ok := s.openClient(r.Context(), clientID); !ok {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "this app's client id isn't one this hub gave out: register again")
		return
	}
	if !oneResource(f["resource"], s.resource()) {
		oauthError(w, http.StatusBadRequest, "invalid_target", "tokens from this hub are for "+s.resource())
		return
	}
	var tokens store.OAuthTokens
	var err error
	switch f.Get("grant_type") {
	case "authorization_code":
		tokens, err = s.Pages.Store.ExchangeCode(r.Context(), f.Get("code"), clientID, f.Get("redirect_uri"),
			f.Get("code_verifier"), s.resource(), config.OAuthAccessTTL, config.OAuthRefreshTTL)
	case "refresh_token":
		tokens, err = s.Pages.Store.ExchangeRefresh(r.Context(), f.Get("refresh_token"), clientID, s.resource(),
			config.OAuthAccessTTL, config.OAuthRefreshTTL)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "grant_type: authorization_code or refresh_token")
		return
	}
	if errors.Is(err, store.ErrInvalidGrant) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the code or refresh token is unknown, used, expired, "+
			"or for another app: sign in again")
		return
	}
	if err != nil {
		s.Log.Error("issue tokens", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "try again")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  tokens.Access,
		"token_type":    "Bearer",
		"expires_in":    int(time.Until(tokens.AccessExpires).Seconds()),
		"refresh_token": tokens.Refresh,
		"scope":         oauthScope,
	})
}

// revokeApp ends one connected app's access, from the home screen, which names the grant
// by its hidden id. The app's next request to /mcp is refused, and so is its next renewal.
func (s *server) revokeApp(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		writeError(w, http.StatusUnauthorized, "sign in to end an app's access")
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if !s.readJSON(w, r, &in) {
		return
	}
	err := s.Pages.Store.RevokeGrant(r.Context(), in.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "this app's access had already ended: reload the page")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// oauthError answers as OAuth asks: an error code and a description of what to do.
func oauthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

// sessionTag names the owner's session without its secret, to bind an Allow screen to
// the browser it was shown in. It's "" when the request isn't signed in.
func (s *server) sessionTag(r *http.Request) string {
	if !s.signedIn(r) {
		return ""
	}
	c, _ := r.Cookie(s.cookieName())
	sum := sha256.Sum256([]byte("session:" + c.Value))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// secret is the hub's signing secret, read once.
func (s *server) secret(ctx context.Context) ([]byte, error) {
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	if s.oauth.secret == nil {
		k, err := s.Pages.Store.OAuthSecret(ctx)
		if err != nil {
			return nil, err
		}
		s.oauth.secret = k
	}
	return s.oauth.secret, nil
}

// seal signs v as JSON for one purpose: what's sealed as a client id can't be passed off as
// an Allow request, or the other way round.
func (s *server) seal(ctx context.Context, purpose string, v any) (string, error) {
	key, err := s.secret(ctx)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(b)
	return payload + "." + mac(key, purpose, payload), nil
}

// unseal checks what seal made and decodes it into v.
func (s *server) unseal(ctx context.Context, purpose, sealed string, v any) bool {
	payload, sig, ok := strings.Cut(sealed, ".")
	if !ok {
		return false
	}
	key, err := s.secret(ctx)
	if err != nil {
		s.Log.Error("read the signing secret", "err", err)
		return false
	}
	if !hmac.Equal([]byte(sig), []byte(mac(key, purpose, payload))) {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	return err == nil && json.Unmarshal(b, v) == nil
}

func mac(key []byte, purpose, payload string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(purpose + ":" + payload))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func (s *server) signClient(ctx context.Context, c oauthClient) (string, error) {
	sealed, err := s.seal(ctx, "client", c)
	return clientIDPrefix + sealed, err
}

func (s *server) openClient(ctx context.Context, id string) (oauthClient, bool) {
	var c oauthClient
	rest, ok := strings.CutPrefix(id, clientIDPrefix)
	if !ok || !s.unseal(ctx, "client", rest, &c) || len(c.RedirectURIs) == 0 {
		return oauthClient{}, false
	}
	return c, true
}

func (s *server) signRequest(ctx context.Context, req authRequest) (string, error) {
	return s.seal(ctx, "authorize", req)
}

func (s *server) openRequest(ctx context.Context, sealed string) (authRequest, bool) {
	var req authRequest
	ok := s.unseal(ctx, "authorize", sealed, &req)
	return req, ok
}
