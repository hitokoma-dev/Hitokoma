package kit

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// Modules and chunks have content hashes in their names, so they're cached forever.
// Files that keep their names across releases are checked again after a day, so a new
// release reaches every browser.
func TestCaching(t *testing.T) {
	k, err := LoadFS(fstest.MapFS{
		"importmap.json":            {Data: []byte(`{"imports":{"hitokoma":"/kit/v1/hitokoma-AB12CD34.js"}}`)},
		"exports.json":              {Data: []byte(`{"hitokoma":["usePageData"]}`)},
		"theme.css":                 {Data: []byte(":root{}")},
		"kit.json":                  {Data: []byte(`{"styles":"styles-0A1B2C3D.css"}`)},
		"styles-0A1B2C3D.css":       {Data: []byte(".hk-page{}")},
		"hitokoma-AB12CD34.js":      {Data: []byte("export {}")},
		"chunks/chunk-EF56GH78.js":  {Data: []byte("export {}")},
		"tailwind.js":               {Data: []byte("")},
		"hitokoma-AB12CD34.js.html": {Data: []byte("")},
	})
	if err != nil {
		t.Fatal(err)
	}
	forever := "public, max-age=31536000, immutable"
	day := "public, max-age=86400"
	for path, want := range map[string]string{
		"/kit/v1/hitokoma-AB12CD34.js":      forever,
		"/kit/v1/chunks/chunk-EF56GH78.js":  forever,
		"/kit/v1/styles-0A1B2C3D.css":       forever,
		"/kit/v1/tailwind.js":               day,
		"/kit/v1/hitokoma-AB12CD34.js.html": day,
	} {
		rec := httptest.NewRecorder()
		k.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d", path, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control %q, want %q", path, got, want)
		}
	}
}

// The built kit serves every font a page can use: Geist and Geist Mono, for every style.
// The styles' stylesheet comes with it.
func TestBuiltKitHasEveryFont(t *testing.T) {
	k, err := Load()
	if errors.Is(err, ErrNotBuilt) {
		t.Fatal("the kit isn't built: internal/kit/dist is committed, so run make kit and commit it")
	}
	if err != nil {
		t.Fatal(err)
	}
	css, err := fs.ReadFile(k.files, "fonts.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range []string{`"Geist Variable"`, `"Geist Mono Variable"`} {
		if !strings.Contains(string(css), "font-family:"+family) {
			t.Errorf("fonts.css doesn't declare %s", family)
		}
	}
	for _, f := range []string{"fonts/geist.woff2", "fonts/geist-mono.woff2"} {
		if _, err := fs.Stat(k.files, f); err != nil {
			t.Errorf("the kit has no %s: %v", f, err)
		}
	}
}

// The styles' name carries a hash of their content, so a new kit never meets an old
// stylesheet in a reader's cache.
func TestStylesAreNamedForTheirContent(t *testing.T) {
	k, err := Load()
	if errors.Is(err, ErrNotBuilt) {
		t.Fatal("the kit isn't built: internal/kit/dist is committed, so run make kit and commit it")
	}
	if err != nil {
		t.Fatal(err)
	}
	css, err := fs.ReadFile(k.files, k.styles)
	if err != nil {
		t.Fatalf("the kit has no %s: %v", k.styles, err)
	}
	sum := sha256.Sum256(css)
	want := "styles-" + strings.ToUpper(hex.EncodeToString(sum[:])[:8]) + ".css"
	if k.styles != want {
		t.Errorf("styles are named %s, want %s for their content", k.styles, want)
	}
	if got := k.StylesURL("https://hub.example.com/"); got != "https://hub.example.com/kit/v1/"+want {
		t.Errorf("StylesURL = %s", got)
	}
}
