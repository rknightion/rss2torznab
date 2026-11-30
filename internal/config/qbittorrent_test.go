package config

import (
	"slices"
	"strings"
	"testing"
)

func TestQBittorrent(t *testing.T) {
	const base = validYAML + "qbittorrent:\n"
	c, err := Parse([]byte(base+"  url: http://qbittorrent:8080\n  category: sonarr\n  username: u\n  password: PLACEHOLDERPASS\n"), envOf(nil), "v1")
	if err != nil || !slices.Contains(c.Secrets(), "PLACEHOLDERPASS") {
		t.Fatalf("%v", err)
	}
	for name, y := range map[string]string{
		"category": "  url: http://qbittorrent:8080\n",
		"url":      "  url: qbittorrent\n  category: sonarr\n",
		"together": "  url: http://qbittorrent:8080\n  category: sonarr\n  username: u\n",
	} {
		if _, err := Parse([]byte(base+y), envOf(nil), "v1"); err == nil || !strings.Contains(err.Error(), "qbittorrent") || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
