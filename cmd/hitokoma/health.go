package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// health checks that the hub on this machine answers, for a container's health check.
// The image has no shell or curl, so the program checks itself.
func health(args []string) int {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	addr := os.Getenv("HITOKOMA_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	fs.StringVar(&addr, "addr", addr, "the address the hub listens on (env HITOKOMA_ADDR)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := checkHealth(addr, 3*time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "hub not healthy:", err)
		return 1
	}
	fmt.Println("ok")
	return 0
}

// checkHealth asks the hub listening on addr for /healthz, on this machine. Only an HTTP
// 200 within the timeout is healthy.
func checkHealth(addr string, timeout time.Duration) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	// A hub listening on every address answers on this machine's loopback.
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// Not a forged request: the address is the hub's own, from its own settings.
	url := "http://" + net.JoinHostPort(host, port) + "/healthz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil) //nolint:gosec
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return errors.New("it answered " + resp.Status)
	}
	return nil
}
