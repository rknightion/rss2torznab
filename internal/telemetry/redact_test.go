package telemetry

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"
)

func TestRedactorRemovesSecretsEverywhere(t *testing.T) {
	secrets := []string{"APIKEY0123456789", "RSSKEYPLACEHOLDER", "SONARRKEY99", "OTLPTOKENXYZ"}
	var buf bytes.Buffer
	log := slog.New(NewRedactor(slog.NewJSONHandler(&buf, nil), secrets))
	for _, s := range secrets {
		uerr := &url.Error{Op: "Get", URL: "https://tracker.example.invalid/torrent/download/5." + s, Err: errors.New("timeout")}
		log.Info("message carries "+s,
			"attr", s,
			"path", "https://tracker.example.invalid/rss/1."+s,
			"query", "http://cache.example.invalid/download/5?apikey="+s+"&form=standard",
			"userinfo", "https://user:"+s+"@host.example.invalid/x",
			"err", fmt.Errorf("fetch: %w", uerr),
			slog.Group("g", "nested", s))
	}
	out := buf.String()
	for _, s := range secrets {
		if strings.Contains(out, s) {
			t.Errorf("secret %q leaked: %s", s, out)
		}
	}
	if !strings.Contains(out, Mask) {
		t.Fatalf("nothing was masked: %s", out)
	}
}
