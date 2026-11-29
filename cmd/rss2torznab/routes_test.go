package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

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
