package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/normalise"
)

func TestNormaliseTSV(t *testing.T) {
	prof, err := normalise.ProfileFromConfig(config.Site{
		ReleaseGroup:    "EXAMPLEGRP",
		DailyCategories: []string{"Soaps"},
	})
	if err != nil {
		t.Fatal(err)
	}
	in := strings.Join([]string{
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\t30\tHD1080p",
		"",
		"Cinder Hollow (1977) mkv\t44\tSD",
		"Night Quiz [540p mp4]\t5\tSD",
		"Plain Title No Columns",
	}, "\n")
	want := strings.Join([]string{
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\tstandard\tHarbour.Lights.S12E34.1080p.HDTV.h264-EXAMPLEGRP\ttrue",
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\tdaily\tHarbour.Lights.2026.11.29.1080p.HDTV.h264-EXAMPLEGRP\ttrue",
		"Cinder Hollow (1977) mkv\tone-off\tCinder.Hollow.1977.HDTV.h264-EXAMPLEGRP\ttrue",
		"Night Quiz [540p mp4]\traw\tNight Quiz [540p mp4]\tfalse",
		"Plain Title No Columns\traw\tPlain Title No Columns\tfalse",
		"",
	}, "\n")
	var out bytes.Buffer
	if err := normaliseTSV(strings.NewReader(in), &out, prof, map[int]string{30: "Soaps"}, false); err != nil {
		t.Fatal(err)
	}
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestNormaliseTSVExplain(t *testing.T) {
	prof, err := normalise.ProfileFromConfig(config.Site{
		ReleaseGroup:    "EXAMPLEGRP",
		DailyCategories: []string{"Soaps"},
		Types: []config.SiteType{
			{Name: "SD", Category: 5030},
			{Name: "SD Pack", Category: 5030, Pack: true},
			{Name: "HD1080p", Category: 5040},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	in := strings.Join([]string{
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\t30\tHD1080p",
		"Harbour Lights 2013 Yearly Pack\t30\tSD Pack",
		"Plain Title No Columns",
		"S01E01 [1080p]\t1\tHD1080p",
		"Night Owls: Series 45 - Wraith (May 2026) [mp3]\t1\tSD",
		"Night Quiz [540p mp4]\t5\tSD",
		"Drift Cove S02E05 [1080p]",
	}, "\n")
	want := strings.Join([]string{
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\tstandard\tHarbour.Lights.S12E34.1080p.HDTV.h264-EXAMPLEGRP\ttrue\t",
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\tdaily\tHarbour.Lights.2026.11.29.1080p.HDTV.h264-EXAMPLEGRP\ttrue\t",
		"Harbour Lights 2013 Yearly Pack\traw\tHarbour Lights 2013 Yearly Pack\tfalse\t" + normalise.ReasonPackPhrase,
		"Plain Title No Columns\traw\tPlain Title No Columns\tfalse\t" + normalise.ReasonNoMarker,
		"S01E01 [1080p]\traw\tS01E01 [1080p]\tfalse\t" + normalise.ReasonEmptyName,
		"Night Owls: Series 45 - Wraith (May 2026) [mp3]\traw\tNight Owls: Series 45 - Wraith (May 2026) [mp3]\tfalse\t" + normalise.ReasonSeriesEpisodeNoDate,
		"Night Quiz [540p mp4]\traw\tNight Quiz [540p mp4]\tfalse\t" + normalise.ReasonNoForm,
		"Drift Cove S02E05 [1080p]\tstandard\tDrift.Cove.S02E05.1080p.HDTV.h264-EXAMPLEGRP\ttrue\t",
		"",
	}, "\n")
	var out bytes.Buffer
	if err := normaliseTSV(strings.NewReader(in), &out, prof, map[int]string{30: "Soaps"}, true); err != nil {
		t.Fatal(err)
	}
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestNormaliseMainExplainFlag(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfgYAML := `public_url: "http://rss2torznab.example.invalid:8080"
api_key: "PLACEHOLDERKEY_PLACEHOLDERKEY_12"
site:
  adapter: unit3d
  base_url: "https://tracker.example.invalid"
  rss_key: "PLACEHOLDERKEY"
  release_group: EXAMPLEGRP
  daily_categories: [Soaps]
  categories:
    - {id: 30, name: Soaps}
  types:
    - {name: SD, category: 5030}
    - {name: HD1080p, category: 5040}
feeds:
  - name: latest
    id: 1
    interval: 2h
`
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	in := strings.Join([]string{
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\t30\tHD1080p",
		"Plain Title No Columns",
		"Night Quiz [540p mp4]",
	}, "\n")

	var defaultOut, defaultErr bytes.Buffer
	if code := normaliseMain([]string{"--config", cfgPath}, strings.NewReader(in), &defaultOut, &defaultErr); code != 0 {
		t.Fatalf("default exit %d: %s", code, defaultErr.String())
	}
	wantDefault := strings.Join([]string{
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\tstandard\tHarbour.Lights.S12E34.1080p.HDTV.h264-EXAMPLEGRP\ttrue",
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\tdaily\tHarbour.Lights.2026.11.29.1080p.HDTV.h264-EXAMPLEGRP\ttrue",
		"Plain Title No Columns\traw\tPlain Title No Columns\tfalse",
		"Night Quiz [540p mp4]\traw\tNight Quiz [540p mp4]\tfalse",
		"",
	}, "\n")
	if defaultOut.String() != wantDefault {
		t.Errorf("default output:\n%s\nwant:\n%s", defaultOut.String(), wantDefault)
	}

	var explainOut, explainErr bytes.Buffer
	if code := normaliseMain([]string{"--config", cfgPath, "--explain"}, strings.NewReader(in), &explainOut, &explainErr); code != 0 {
		t.Fatalf("--explain exit %d: %s", code, explainErr.String())
	}
	wantExplain := strings.Join([]string{
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\tstandard\tHarbour.Lights.S12E34.1080p.HDTV.h264-EXAMPLEGRP\ttrue\t",
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]\tdaily\tHarbour.Lights.2026.11.29.1080p.HDTV.h264-EXAMPLEGRP\ttrue\t",
		"Plain Title No Columns\traw\tPlain Title No Columns\tfalse\t" + normalise.ReasonNoMarker,
		"Night Quiz [540p mp4]\traw\tNight Quiz [540p mp4]\tfalse\t" + normalise.ReasonNoForm,
		"",
	}, "\n")
	if explainOut.String() != wantExplain {
		t.Errorf("--explain output:\n%s\nwant:\n%s", explainOut.String(), wantExplain)
	}
}
