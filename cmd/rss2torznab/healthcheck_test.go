package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func serverOn(t *testing.T, status int) (port string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	_, port, _ = net.SplitHostPort(srv.Listener.Addr().String())
	return port
}

func noEnv(string) string { return "" }

func TestHealthURL(t *testing.T) {
	for in, want := range map[string]string{
		":8080":           "http://127.0.0.1:8080/health",
		"0.0.0.0:8080":    "http://127.0.0.1:8080/health",
		"[::]:8080":       "http://[::1]:8080/health",
		"127.0.0.1:9000":  "http://127.0.0.1:9000/health",
		"[::1]:8080":      "http://[::1]:8080/health",
		"10.1.2.3:8080":   "http://10.1.2.3:8080/health",
		"app.internal:81": "http://app.internal:81/health",
		"8080":            "http://127.0.0.1:8080/health",
	} {
		got, err := healthURL(in)
		if err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "host", "host:", ":port", ":0"} {
		if got, err := healthURL(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func TestHealthcheckExitCodes(t *testing.T) {
	c := &http.Client{Timeout: 5 * time.Second}
	ok, down := serverOn(t, 200), serverOn(t, 503)
	closed := httptest.NewServer(http.NotFoundHandler())
	_, closedPort, _ := net.SplitHostPort(closed.Listener.Addr().String())
	closed.Close()
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "RSS2TORZNAB_LISTEN" {
				return v
			}
			return ""
		}
	}
	for _, tc := range []struct {
		name   string
		args   []string
		getenv func(string) string
		want   int
	}{
		{"200 from --listen", []string{"--listen", "127.0.0.1:" + ok}, noEnv, 0},
		{"503 is unhealthy", []string{"--listen", "127.0.0.1:" + down}, noEnv, 1},
		{"connection refused is unhealthy", []string{"--listen", "127.0.0.1:" + closedPort}, noEnv, 1},
		{"port from the environment", nil, env(":" + ok), 0},
		{"flag beats the environment", []string{"--listen=:" + ok}, env(":" + down), 0},
		{"a bad listen address is unhealthy", []string{"--listen", "nonsense"}, noEnv, 1},
		{"a bad flag is unhealthy", []string{"--nope"}, noEnv, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := healthcheck(tc.args, tc.getenv, c, io.Discard); got != tc.want {
				t.Fatalf("exit %d, want %d", got, tc.want)
			}
		})
	}
}

func TestHealthcheckReadsListenFromConfig(t *testing.T) {
	port := serverOn(t, 200)
	cfg := t.TempDir() + "/config.yaml"
	if err := os.WriteFile(cfg, []byte("listen: \"127.0.0.1:"+port+"\"\nsite:\n  adapter: unit3d\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := healthcheck([]string{"--config", cfg}, noEnv, &http.Client{Timeout: time.Second}, io.Discard); code != 0 {
		t.Fatalf("exit %d, want 0: the probe should use the configured listen address", code)
	}
	// The environment still wins over the file, as it does for serve.
	env := func(k string) string {
		if k == "RSS2TORZNAB_LISTEN" {
			return "127.0.0.1:1"
		}
		return ""
	}
	if code := healthcheck([]string{"--config", cfg}, env, &http.Client{Timeout: time.Second}, io.Discard); code != 1 {
		t.Fatalf("exit %d, want 1 with the environment pointing elsewhere", code)
	}
}
