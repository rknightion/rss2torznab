package config

import (
	"slices"
	"strings"
	"testing"
)

const sonarrYAML = "sonarr:\n  url: http://sonarr.example.invalid:8989\n  api_key: PLACEHOLDERKEY\n"

func TestUmbrellaSeries(t *testing.T) {
	c, err := Parse([]byte(validYAML), envOf(nil), "v1")
	if err != nil || len(c.Sonarr.UmbrellaSeries) != 0 {
		t.Fatalf("default: %v %v", c.Sonarr.UmbrellaSeries, err)
	}
	c, err = Parse([]byte(validYAML+sonarrYAML+"  umbrella_series: [123931, 81903]\n"), envOf(nil), "v1")
	if err != nil || !slices.Equal(c.Sonarr.UmbrellaSeries, []int64{123931, 81903}) {
		t.Fatalf("parsed: %v %v", c.Sonarr.UmbrellaSeries, err)
	}
	bad := map[string]string{
		"needs sonarr.url": validYAML + "sonarr:\n  umbrella_series: [123931]\n",
		"zero id":          validYAML + sonarrYAML + "  umbrella_series: [0]\n",
		"negative id":      validYAML + sonarrYAML + "  umbrella_series: [123931, -4]\n",
	}
	for name, y := range bad {
		_, err := Parse([]byte(y), envOf(nil), "v1")
		if err == nil || !strings.Contains(err.Error(), "sonarr.umbrella_series") {
			t.Errorf("%s: got %v, want an error naming sonarr.umbrella_series", name, err)
		}
	}
}
