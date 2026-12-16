package mcp

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// An app that signed in (internal/server/oauth.go) uses /mcp with its access token. The
// sign-in itself is tested in the server; here the grant is made in the store.

const appHost = "hub.example"

// appHub is a hub at an https address, with an app allowed and its tokens.
func appHub(t *testing.T, ttl time.Duration) (*testutil.Hub, string, store.OAuthTokens) {
	t.Helper()
	return appHubFor(t, ttl, "https://"+appHost+"/mcp")
}

// appHubFor is appHub with the app's token made for resource.
func appHubFor(t *testing.T, ttl time.Duration, resource string) (*testutil.Hub, string, store.OAuthTokens) {
	t.Helper()
	hub := testutil.New(t)
	hub.Pages.PublicURL = "https://" + appHost
	ts := httptest.NewServer(Handler(hub.Pages, guides(), quiet))
	t.Cleanup(ts.Close)
	verifier := "a-verifier-long-enough-for-pkce-0123456789abcdefghijk"
	sum := sha256.Sum256([]byte(verifier))
	link, err := hub.Store.NewSignInLink(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	session, err := hub.Store.SignIn(t.Context(), link, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	code, err := hub.Store.Grant(t.Context(), session, store.OAuthGrant{ClientID: "c", ClientName: "ChatGPT",
		RedirectHost: "chatgpt.com", Resource: resource},
		base64.RawURLEncoding.EncodeToString(sum[:]), "https://chatgpt.com/cb", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := hub.Store.ExchangeCode(t.Context(), code, "c", "", verifier, "", ttl, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return hub, ts.URL, tokens
}

// The app's wait for messages ends with a refusal when the owner revokes it, and takes
// nothing: the message waits for whoever still has access. The hub's key goes on working,
// on the internal address too.
func TestAnAppsWaitEndsWhenItsAccessIsRevoked(t *testing.T) {
	hub, url, tokens := appHub(t, time.Hour)
	s, err := connect(t, url, "Bearer "+tokens.Access, appHost)
	if err != nil {
		t.Fatalf("connect with the app's token: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	p := hub.CreatePage(t, "signups")

	done := make(chan string, 1)
	go func() {
		res, err := s.CallTool(t.Context(), &sdk.CallToolParams{Name: "wait_for_messages", Arguments: map[string]any{"page": "signups", "seconds": 5}})
		if err != nil {
			done <- "error: " + err.Error()
			return
		}
		done <- text(res)
	}()
	time.Sleep(100 * time.Millisecond)
	grants, err := hub.Store.Grants(t.Context())
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants: %v, %v", grants, err)
	}
	if err := hub.Store.RevokeGrant(t.Context(), grants[0].ID); err != nil {
		t.Fatal(err)
	}
	sent, _ := hub.Pages.Send(t.Context(), "signups", pages.SendIn{ID: p.ID, Key: "m-1", Text: "Still here?"})
	select {
	case said := <-done:
		if !strings.Contains(said, "revoked") || strings.Contains(said, "Still here?") {
			t.Errorf("the revoked app's wait said: %s", said)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the wait didn't end")
	}

	if _, err := connect(t, url, "Bearer "+tokens.Access, appHost); err == nil {
		t.Error("a revoked app connected again")
	}
	k, err := connect(t, url, "Bearer "+hub.Key, "")
	if err != nil {
		t.Fatalf("the hub's key on the internal address: %v", err)
	}
	t.Cleanup(func() { _ = k.Close() })
	got, err := hub.Pages.Collect(t.Context(), hub.Key, "signups", pages.CollectIn{})
	if err != nil || len(got) != 1 || got[0].ID != sent.ID {
		t.Errorf("the key right after: %+v, %v", got, err)
	}
}

// An access token past its hour is refused, and the app is told to renew it.
func TestAnExpiredTokenIsRefused(t *testing.T) {
	_, url, tokens := appHub(t, -time.Second)
	if _, err := connect(t, url, "Bearer "+tokens.Access, appHost); err == nil {
		t.Error("an expired token connected")
	}
}
