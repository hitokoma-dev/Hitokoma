package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// homeAt makes dir the home directory for the test, where every system looks for it:
// HOME, and USERPROFILE on Windows. "" means there is none.
func homeAt(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// abs is path as the hub makes it absolute: on Windows, on the current drive.
func abs(t *testing.T, path string) string {
	t.Helper()
	a, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDefaults(t *testing.T) {
	home := t.TempDir()
	homeAt(t, home)
	cfg, err := Load(nil, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:8080" || cfg.PublicURL != "http://127.0.0.1:8080" || cfg.DataDir != filepath.Join(home, ".hitokoma") {
		t.Errorf("defaults: %+v", cfg)
	}
}

func TestFlagsWinOverTheEnvironment(t *testing.T) {
	vars := map[string]string{
		"HITOKOMA_ADDR": "127.0.0.1:9000", "HITOKOMA_DATA_DIR": "/var/lib/hitokoma",
		"HITOKOMA_PUBLIC_URL": "https://pages.example.com", "HITOKOMA_LOG_LEVEL": "debug",
	}
	cfg, err := Load(nil, env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:9000" || cfg.DataDir != abs(t, "/var/lib/hitokoma") || cfg.PublicURL != "https://pages.example.com" ||
		cfg.LogLevel.String() != "DEBUG" {
		t.Errorf("from the environment: %+v", cfg)
	}
	cfg, err = Load([]string{"-addr", "127.0.0.1:9001", "-public-url", "https://other.example.com/", "-data-dir", "/srv/h"}, env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:9001" || cfg.PublicURL != "https://other.example.com" || cfg.DataDir != abs(t, "/srv/h") {
		t.Errorf("flags should win: %+v", cfg)
	}
}

// The data directory is absolute, so the hub and a command run from another directory
// find the same database.
func TestTheDataDirectoryIsAbsolute(t *testing.T) {
	dir, err := ResolveDataDir("data")
	if err != nil || !filepath.IsAbs(dir) || filepath.Base(dir) != "data" {
		t.Errorf("a relative directory: %q, %v", dir, err)
	}
	homeAt(t, "")
	if _, err := ResolveDataDir(""); err == nil || !strings.Contains(err.Error(), "-data-dir") {
		t.Errorf("no home directory: %v, want an error naming -data-dir", err)
	}
}

// Away from this machine the hub's address must be https: over plain http, browsers leave
// out what the sealed frame checks, and no page would render.
func TestThePublicAddress(t *testing.T) {
	homeAt(t, t.TempDir())
	ok := map[string]struct {
		args []string
		want string
	}{
		"this machine by default":       {nil, "http://127.0.0.1:8080"},
		"another port":                  {[]string{"-addr", "127.0.0.1:9000"}, "http://127.0.0.1:9000"},
		"localhost":                     {[]string{"-addr", "localhost:8080"}, "http://localhost:8080"},
		"every address, as a container": {[]string{"-addr", "0.0.0.0:8080"}, "http://localhost:8080"},
		"https behind a tunnel":         {[]string{"-public-url", "https://hub.example.ts.net"}, "https://hub.example.ts.net"},
		"plain http on this machine":    {[]string{"-public-url", "http://localhost:5173"}, "http://localhost:5173"},
		// A browser leaves a scheme's own port out of the Host it sends, so it's dropped.
		"https with its own port": {[]string{"-public-url", "https://pages.example.com:443"}, "https://pages.example.com"},
		"https on another port":   {[]string{"-public-url", "https://pages.example.com:8443"}, "https://pages.example.com:8443"},
	}
	for name, tc := range ok {
		t.Run(name, func(t *testing.T) {
			cfg, err := Load(tc.args, env(nil))
			if err != nil || cfg.PublicURL != tc.want {
				t.Errorf("the public address is %q, %v; want %q", cfg.PublicURL, err, tc.want)
			}
		})
	}
	refused := map[string]struct {
		args []string
		want string
	}{
		"plain http on another machine":    {[]string{"-public-url", "http://pages.example.com"}, "pages can't render"},
		"a LAN address with no public URL": {[]string{"-addr", "192.168.1.20:8080"}, "set -public-url"},
		"a path":                           {[]string{"-public-url", "https://example.com/hub"}, "scheme and host only"},
		"a query":                          {[]string{"-public-url", "https://example.com?x=1"}, "scheme and host only"},
		"a user name":                      {[]string{"-public-url", "https://me@example.com"}, "scheme and host only"},
		"no scheme":                        {[]string{"-public-url", "pages.example.com"}, "scheme and host only"},
		"another scheme":                   {[]string{"-public-url", "ftp://example.com"}, "scheme and host only"},
		"an address with no port":          {[]string{"-addr", "127.0.0.1"}, "invalid address"},
		"an unknown log level":             {[]string{"-log-level", "loud"}, "invalid log level"},
		"a stray word":                     {[]string{"serve", "-addr", "127.0.0.1:1"}, "unexpected arguments"},
	}
	for name, tc := range refused {
		t.Run(name, func(t *testing.T) {
			_, err := Load(tc.args, env(nil))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want an error containing %q, got %v", tc.want, err)
			}
		})
	}
}
