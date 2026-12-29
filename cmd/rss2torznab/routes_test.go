package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/torznab"
	"github.com/rknightion/rss2torznab/internal/webui"
)

func TestServerSpanPaths(t *testing.T) {
	const key = "PLACEHOLDERKEY"
	api := torznab.New(torznab.Config{APIKey: key}, torznab.Deps{})
	h := newHTTPServer("", routes(api.Handler(), http.NotFoundHandler())).Handler
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	ctx, parent := tp.Tracer("test").Start(t.Context(), "request")
	defer parent.End()

	for _, tc := range []struct {
		path, query string
		status      int
	}{
		{"/api", "t=caps&apikey=" + key, http.StatusOK},
		{"/download/0", "apikey=" + key, http.StatusNotFound},
	} {
		recorder.Reset()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", tc.path+"?"+tc.query, nil))
		if w.Code != tc.status || (tc.path == "/api" && !strings.Contains(w.Body.String(), "<caps>")) {
			t.Fatalf("%s: unexpected response (status %d)", tc.path, w.Code)
		}
		found := false
		for _, span := range recorder.Ended() {
			for _, attr := range span.Attributes() {
				if matches := strings.Contains(attr.Value.String(), key); matches || attr.Key == semconv.URLQueryKey {
					t.Errorf("%s: unexpected %s (fixture match: %t)", tc.path, attr.Key, matches)
				}
				if span.SpanKind() == trace.SpanKindServer && attr.Key == semconv.URLPathKey && attr.Value.AsString() == tc.path {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("%s: no matching server span", tc.path)
		}
	}
}

func TestServerDeadlines(t *testing.T) {
	ui := webui.New(webui.Config{App: &config.Config{APIKey: "PLACEHOLDERKEY"}}, webui.Deps{})
	srv := newHTTPServer("", routes(http.NotFoundHandler(), ui.Handler()))
	if srv.ReadTimeout != time.Minute || srv.IdleTimeout != 2*time.Minute {
		t.Errorf("read timeout %v, idle timeout %v", srv.ReadTimeout, srv.IdleTimeout)
	}
	srv.ReadTimeout /= 300 // Scale one minute to 200 ms for the loopback request.
	ts := httptest.NewUnstartedServer(nil)
	ts.Config = srv
	ts.Start()
	defer ts.Close()

	conn, err := net.DialTimeout("tcp", ts.Listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	const partial = "POST /ui/api/login HTTP/1.1\r\nHost: app.example.invalid\r\nContent-Length: 32\r\n\r\n{"
	if _, err := io.WriteString(conn, partial); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("waiting for server to close connection: %v", err)
	}
	if !strings.HasPrefix(string(reply), "HTTP/1.1 400 ") {
		t.Fatal("expected a bad request response to incomplete sign-in")
	}
}

func TestRoutesKeepTorznabPathsFromTheInterface(t *testing.T) {
	named := func(n string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(n)) })
	}
	h := routes(named("api"), named("ui"))
	for path, want := range map[string]string{
		"/api": "api", "/api?t=caps": "api", "/download/1": "api", "/health": "api",
		"/": "ui", "/assets/x.js": "ui", "/ui/api/status": "ui", "/api/x": "ui",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if got := w.Body.String(); got != want {
			t.Errorf("%s went to %q, want %q", path, got, want)
		}
	}
}
