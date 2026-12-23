package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validYAML = `
public_url: http://cache.example.invalid:8080
api_key: 0123456789abcdef0123456789abcdef
site:
  base_url: https://tracker.example.invalid
  rss_key: PLACEHOLDERKEY
  release_group: GRP
  categories:
    - {id: 11, name: Drama}
  types:
    - {name: SD, category: 5030}
    - {name: HD, category: 5040}
feeds:
  - {name: latest, id: 1}
`

func envOf(m map[string]string) Env {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestDefaultsApply(t *testing.T) {
	c, err := Parse([]byte(validYAML), envOf(nil), "v1")
	if err != nil {
		t.Fatal(err)
	}
	if c.Feeds[0].Interval.D() != 2*time.Hour || c.Feeds[0].Jitter.D() != 10*time.Minute || c.Site.MinGap.D() != 10*time.Second {
		t.Fatalf("defaults not applied: %+v %+v", c.Feeds[0], c.Site.MinGap)
	}
	if *c.Torznab.Seeders != 1 || c.Site.UserAgent != "rss2torznab/v1" {
		t.Fatalf("seeders %d, ua %q", *c.Torznab.Seeders, c.Site.UserAgent)
	}
}

func TestFloorsFailWithKeyName(t *testing.T) {
	cases := map[string]string{
		"feeds[0].interval": strings.Replace(validYAML, "{name: latest, id: 1}", "{name: latest, id: 1, interval: 29m, jitter: 0s}", 1),
		"feeds[0].jitter":   strings.Replace(validYAML, "{name: latest, id: 1}", "{name: latest, id: 1, interval: 40m, jitter: 11m}", 1),
		"site.min_gap":      strings.Replace(validYAML, "  release_group: GRP", "  release_group: GRP\n  min_gap: 1s", 1),
		"download.wait_max": validYAML + "download:\n  wait_max: 71s\n",
	}
	for key, y := range cases {
		_, err := Parse([]byte(y), envOf(nil), "v1")
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s: got %v, want an error naming the key", key, err)
		}
	}
}

func TestCatalogueCollectorNameIsNotAFeedName(t *testing.T) {
	y := strings.Replace(validYAML, "{name: latest, id: 1}", "{name: sonarr_catalogue, id: 1}", 1)
	if _, err := Parse([]byte(y), envOf(nil), "v1"); err != nil {
		t.Fatalf("without Sonarr the name is free: %v", err)
	}
	_, err := Parse([]byte(y+"sonarr:\n  url: http://sonarr.example.invalid\n  api_key: PLACEHOLDERKEY\n"), envOf(nil), "v1")
	if err == nil || !strings.Contains(err.Error(), "feeds[0].name") {
		t.Fatalf("got %v, want an error naming feeds[0].name", err)
	}
}

func TestSiteTypesValidation(t *testing.T) {
	const block = "  types:\n    - {name: SD, category: 5030}\n    - {name: HD, category: 5040}\n"
	if !strings.Contains(validYAML, block) {
		t.Fatal("fixture block moved")
	}
	cases := map[string]string{
		"missing":   strings.Replace(validYAML, block, "", 1),
		"empty":     strings.Replace(validYAML, block, "  types: []\n", 1),
		"duplicate": strings.Replace(validYAML, "{name: HD, category: 5040}", "{name: SD, category: 5040}", 1),
		"category":  strings.Replace(validYAML, "category: 5040", "category: 5000", 1),
		"no name":   strings.Replace(validYAML, "{name: HD, category: 5040}", "{category: 5040}", 1),
	}
	for name, y := range cases {
		_, err := Parse([]byte(y), envOf(nil), "v1")
		if err == nil || !strings.Contains(err.Error(), "site.types") {
			t.Errorf("%s: got %v, want an error naming site.types", name, err)
		}
	}
	c, err := Parse([]byte(validYAML), envOf(nil), "v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Site.Types) != 2 || c.Site.Types[1].Name != "HD" || c.Site.Types[1].Category != 5040 {
		t.Fatalf("types = %+v", c.Site.Types)
	}
}

func TestExplicitZeroJitterIsKept(t *testing.T) {
	y := strings.Replace(validYAML, "{name: latest, id: 1}", "{name: latest, id: 1, interval: 30m, jitter: 0s}", 1)
	c, err := Parse([]byte(y), envOf(nil), "v1")
	if err != nil {
		t.Fatal(err)
	}
	if c.Feeds[0].Jitter.D() != 0 {
		t.Fatalf("jitter = %s, want 0", c.Feeds[0].Jitter.D())
	}
}

func TestNoSiteSpecificListDefaults(t *testing.T) {
	c, err := Parse([]byte(validYAML), envOf(nil), "v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Site.CountryTags) != 0 || len(c.Site.DailyCategories) != 0 {
		t.Fatalf("site lists defaulted: %v %v", c.Site.CountryTags, c.Site.DailyCategories)
	}
}

func TestEnvOverridesScalar(t *testing.T) {
	c, err := Parse([]byte(validYAML), envOf(map[string]string{"RSS2TORZNAB_SITE__MIN_GAP": "15s"}), "v1")
	if err != nil {
		t.Fatal(err)
	}
	if c.Site.MinGap.D() != 15*time.Second {
		t.Fatalf("min_gap = %s", c.Site.MinGap.D())
	}
}

func TestSecretFromFileIsTrimmed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(p, []byte("  FROMFILEKEY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Parse([]byte(validYAML), envOf(map[string]string{"RSS2TORZNAB_SITE__RSS_KEY_FILE": p}), "v1")
	if err != nil {
		t.Fatal(err)
	}
	if c.Site.RSSKey != "FROMFILEKEY" {
		t.Fatalf("rss_key = %q", c.Site.RSSKey)
	}
}

func TestMissingSecretNamesKeyNotValue(t *testing.T) {
	y := strings.Replace(validYAML, "  rss_key: PLACEHOLDERKEY\n", "", 1)
	y = strings.Replace(y, "api_key: 0123456789abcdef0123456789abcdef", "api_key: shortsecretvalue", 1)
	_, err := Parse([]byte(y), envOf(nil), "v1")
	if err == nil || !strings.Contains(err.Error(), "site.rss_key") || !strings.Contains(err.Error(), "api_key") {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "shortsecretvalue") {
		t.Fatal("error leaks the secret value")
	}
}
