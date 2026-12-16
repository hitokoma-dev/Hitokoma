package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCheckHealth(t *testing.T) {
	serve := func(h http.HandlerFunc) string {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return strings.TrimPrefix(srv.URL, "http://")
	}
	ok := serve(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"status":"ok"}`)) })
	broken := serve(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	slow := serve(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	})
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	_ = l.Close()

	if err := checkHealth(ok, time.Second); err != nil {
		t.Errorf("a healthy hub: %v", err)
	}
	// A hub listening on every address is asked on this machine.
	_, port, _ := net.SplitHostPort(ok)
	if err := checkHealth("0.0.0.0:"+port, time.Second); err != nil {
		t.Errorf("0.0.0.0: %v", err)
	}
	for name, addr := range map[string]string{"a 500": broken, "too slow": slow, "nothing listening": closed} {
		if err := checkHealth(addr, 200*time.Millisecond); err == nil {
			t.Errorf("%s counted as healthy", name)
		}
	}
}
