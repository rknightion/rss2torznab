package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/rknightion/rss2torznab/internal/torznab"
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
				if matches := strings.Contains(attr.Value.Emit(), key); matches || attr.Key == semconv.URLQueryKey {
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
