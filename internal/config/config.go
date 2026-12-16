// Package config reads Hitokoma's settings from flags and HITOKOMA_* environment variables.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SessionTTL is how long a sign-in lasts, counted from sign-in.
const SessionTTL = 30 * 24 * time.Hour

// SignInLinkTTL is how long a sign-in link printed by `hitokoma login` works.
const SignInLinkTTL = 10 * time.Minute

// How long the parts of an assistant's OAuth sign-in last (internal/server/oauth.go). An
// Allow screen works for OAuthRequestTTL, the code it hands the assistant for
// OAuthCodeTTL; the assistant's access token lasts OAuthAccessTTL and is renewed with a
// refresh token that lasts OAuthRefreshTTL from its last use.
const (
	OAuthRequestTTL = 10 * time.Minute
	OAuthCodeTTL    = time.Minute
	OAuthAccessTTL  = time.Hour
	OAuthRefreshTTL = 30 * 24 * time.Hour
)

// Config holds the hub's settings.
type Config struct {
	// Addr is the address to listen on. It defaults to this machine only.
	Addr string
	// PublicURL is how browsers reach the hub, such as https://pages.example.com. The
	// sealed frame's CSP and import map are built from it, links are printed and returned
	// under it, and the hub answers browsers under no other name.
	PublicURL string
	// DataDir holds the database.
	DataDir  string
	LogLevel slog.Level
	// NoOpen keeps a new hub from opening its sign-in link in a browser.
	NoOpen bool
}

// flags are the hub's settings as given, before they're checked.
type flags struct {
	addr, public, dataDir, level *string
	noOpen                       *bool
}

func flagSet(getenv func(string) string) (*flag.FlagSet, flags) {
	fs := flag.NewFlagSet("hitokoma", flag.ContinueOnError)
	f := flags{
		addr: fs.String("addr", envOr(getenv, "HITOKOMA_ADDR", "127.0.0.1:8080"),
			"address to listen on (env HITOKOMA_ADDR)"),
		public: fs.String("public-url", getenv("HITOKOMA_PUBLIC_URL"),
			"address people open the hub at, behind a tunnel or proxy: https://… ; "+
				"default http://<addr> (env HITOKOMA_PUBLIC_URL)"),
		dataDir: DataDirFlag(fs, getenv),
		level: fs.String("log-level", envOr(getenv, "HITOKOMA_LOG_LEVEL", "info"),
			"debug, info, warn or error (env HITOKOMA_LOG_LEVEL)"),
		noOpen: fs.Bool("no-open", getenv("HITOKOMA_NO_OPEN") != "",
			"don't open the sign-in link in a browser when a new hub first starts (env HITOKOMA_NO_OPEN)"),
	}
	fs.Usage = func() {
		_, _ = fmt.Fprint(fs.Output(), "Usage: hitokoma [flags]\n\nRuns the hub.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	return fs, f
}

// PrintFlags writes the hub's flags and what each does.
func PrintFlags(w io.Writer, getenv func(string) string) {
	fs, _ := flagSet(getenv)
	fs.SetOutput(w)
	fs.PrintDefaults()
}

// Load parses flags, falling back to environment variables and then to defaults. Flags win
// over environment variables.
func Load(args []string, getenv func(string) string) (Config, error) {
	fs, f := flagSet(getenv)
	addr, public, dataDir, level := f.addr, f.public, f.dataDir, f.level
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	// Parsing stops at the first non-flag word, so anything after it, flags included,
	// would be silently ignored.
	if fs.NArg() != 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	cfg := Config{Addr: *addr, NoOpen: *f.noOpen}
	if err := cfg.LogLevel.UnmarshalText([]byte(*level)); err != nil {
		return Config{}, fmt.Errorf("invalid log level %q: use debug, info, warn or error", *level)
	}
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return Config{}, fmt.Errorf("invalid address %q: %w", cfg.Addr, err)
	}
	if cfg.PublicURL, err = publicURL(*public, host, port); err != nil {
		return Config{}, err
	}
	if cfg.DataDir, err = ResolveDataDir(*dataDir); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// DataDirFlag registers -data-dir, shared by the hub and the commands run beside it.
func DataDirFlag(fs *flag.FlagSet, getenv func(string) string) *string {
	return fs.String("data-dir", getenv("HITOKOMA_DATA_DIR"),
		"directory for the database; default ~/.hitokoma (env HITOKOMA_DATA_DIR)")
}

// ResolveDataDir returns the data directory as an absolute path: the one given, or
// ~/.hitokoma. It's absolute so the hub and a command run from another directory find the
// same database.
func ResolveDataDir(given string) (string, error) {
	if given == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", errors.New("can't find a home directory for the hub's data: " +
				"set -data-dir (HITOKOMA_DATA_DIR) to a directory")
		}
		given = filepath.Join(home, ".hitokoma")
	}
	abs, err := filepath.Abs(given)
	if err != nil {
		return "", fmt.Errorf("invalid data directory %q: %w", given, err)
	}
	return abs, nil
}

// publicURL is the address given, or http://<addr> on this machine. Away from this machine
// it must be https: browsers send the headers the sealed frame checks only to addresses
// they trust, so pages wouldn't render over plain http.
func publicURL(given, host, port string) (string, error) {
	if given == "" {
		if !IsLoopback(host) {
			if host == "" || host == "0.0.0.0" || host == "::" {
				// Listening on every address, as a container does: on this machine it's
				// reached as localhost.
				host = "localhost"
			} else {
				return "", fmt.Errorf("the hub listens on %s, which other machines reach: set -public-url "+
					"(HITOKOMA_PUBLIC_URL) to the https:// address people open, from a tunnel or proxy", host)
			}
		}
		return "http://" + net.JoinHostPort(host, port), nil
	}
	u, err := url.Parse(given)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.Trim(u.Path, "/") != "" ||
		u.RawQuery != "" || u.User != nil {
		return "", fmt.Errorf("invalid public URL %q: use a scheme and host only, such as https://pages.example.com", given)
	}
	if u.Scheme == "http" && !IsLoopback(u.Hostname()) {
		return "", fmt.Errorf("the public URL %s is plain http on another machine, where pages can't render: "+
			"browsers only send what the sealed frame checks over https. Put the hub behind HTTPS "+
			"(a tunnel, tailscale serve or a proxy) and set -public-url to that https:// address", given)
	}
	// A browser leaves a scheme's own port out of the Host it sends, so it's left out
	// here too: the hub answers only under this exact name.
	name := u.Host
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		name = u.Hostname()
		if strings.Contains(name, ":") {
			name = "[" + name + "]" // an IPv6 address
		}
	}
	return u.Scheme + "://" + name, nil
}

// PublicURL checks an address given for -public-url and returns it as the hub keeps it.
func PublicURL(given string) (string, error) { return publicURL(given, "", "") }

// IsLoopback reports whether host names this machine.
func IsLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func envOr(getenv func(string) string, key, fallback string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return fallback
}
