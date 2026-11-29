package main

import (
	"bytes"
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
	if err := normaliseTSV(strings.NewReader(in), &out, prof, map[int]string{30: "Soaps"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != want {
		t.Errorf("output:\n%s\nwant:\n%s", out.String(), want)
	}
}
