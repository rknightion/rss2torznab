package normalise

import (
	"testing"

	"github.com/rknightion/rss2torznab/internal/model"
)

func TestRenderEpisode(t *testing.T) {
	p := testProfile(t, nil)
	doc := Parse(model.Release{RawTitle: "The Nannies Who Shaped the Monarchy (28 Nov 2026) [1080p mp4]", CategoryName: "Documentaries", Type: "HD1080p"}, p)
	au := Parse(model.Release{RawTitle: "Fell Rescue Diaries (2nd October 2026) [Web (x264)] [AU]", CategoryName: "Documentaries", Type: "SD"}, p)
	raw := Parse(model.Release{RawTitle: "BBC Regional News Daily Pack (28 Nov 2027)[mp4]", CategoryName: "News", Type: "SD"}, p)
	tests := []struct {
		name   string
		p      Parsed
		series string
		want   string
		wantOK bool
	}{
		{"umbrella name in scene form with the release's own tokens", doc, "Channel 5 (UK) Documentaries", "Channel.5.UK.Documentaries.S2026E62.1080p.HDTV.h264-EXAMPLEGRP", true},
		{"country and source kept as the standard form keeps them", au, "Channel 4 (UK) Documentaries", "Channel.4.UK.Documentaries.S2026E62.AU.WEB-DL.h264-EXAMPLEGRP", true},
		{"an unplaced title is not rendered", raw, "Channel 5 (UK) Documentaries", "", false},
		{"a name with no words is not rendered", doc, "()", "", false},
	}
	for _, tt := range tests {
		got, ok := RenderEpisode(tt.p, tt.series, 2026, 62)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("%s: RenderEpisode = %q, %v; want %q, %v", tt.name, got, ok, tt.want, tt.wantOK)
		}
	}
	if doc.Forms.Has(model.FormStandard) || doc.Season != nil {
		t.Errorf("RenderEpisode changed the parsed release: %+v", doc)
	}
}
