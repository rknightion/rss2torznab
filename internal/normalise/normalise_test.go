package normalise

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/rknightion/rss2torznab/internal/config"
	"github.com/rknightion/rss2torznab/internal/model"
)

func testProfile(t testing.TB, mod func(*config.Site)) Profile {
	t.Helper()
	site := config.Site{
		ReleaseGroup:    "EXAMPLEGRP",
		TitleStrip:      []string{`^PIN\d\s+`},
		CountryTags:     []string{"AU", "NZ", "CA", "IE", "US"},
		DailyCategories: []string{"News", "Soaps", "Sport", "Current Affairs", "Entertainment"},
		FlagLabels:      "unknown",
		Types: []config.SiteType{
			{Name: "SD", Category: 5030}, {Name: "SD Pack", Category: 5030, Pack: true},
			{Name: "HD720p", Category: 5040}, {Name: "HD720p Pack", Category: 5040, Pack: true},
			{Name: "HD1080p", Category: 5040}, {Name: "HD1080p Pack", Category: 5040, Pack: true},
			{Name: "HD2160p", Category: 5045}, {Name: "HD2160p Pack", Category: 5045, Pack: true},
		},
	}
	if mod != nil {
		mod(&site)
	}
	p, err := ProfileFromConfig(site)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func intStr(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

type goldenRow struct {
	raw, cat, typ, forms, rendered, season, from, to, air, year, pack, country, fold, ok string
}

func readGolden(t *testing.T) []goldenRow {
	t.Helper()
	f, err := os.Open("testdata/golden.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []goldenRow
	sc := bufio.NewScanner(f)
	header := false
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !header {
			header = true
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 14 {
			t.Fatalf("golden row has %d columns, want 14: %q", len(c), line)
		}
		rows = append(rows, goldenRow{c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7], c[8], c[9], c[10], c[11], c[12], c[13]})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestGolden(t *testing.T) {
	p := testProfile(t, nil)
	for _, row := range readGolden(t) {
		t.Run(row.raw, func(t *testing.T) {
			got := Parse(model.Release{RawTitle: row.raw, CategoryName: row.cat, Type: row.typ}, p)
			if gotOK := map[bool]string{true: "1", false: "0"}[got.OK]; gotOK != row.ok {
				t.Fatalf("ok = %s, want %s", gotOK, row.ok)
			}
			k := got.Keys()
			var names, rendered []string
			for _, f := range Ordered(k.Forms) {
				names = append(names, FormName(f))
				r, ok := Render(got, f, "")
				if !ok {
					t.Errorf("Render(%s) not ok", FormName(f))
				}
				rendered = append(rendered, r)
			}
			if g := strings.Join(names, ","); g != row.forms {
				t.Errorf("forms = %q, want %q", g, row.forms)
			}
			if g := strings.Join(rendered, "|"); g != row.rendered {
				t.Errorf("rendered = %q, want %q", g, row.rendered)
			}
			air := ""
			if k.AirDate != nil {
				air = k.AirDate.String()
			}
			pack := "0"
			if k.IsPack {
				pack = "1"
			}
			checks := []struct{ name, got, want string }{
				{"season", intStr(k.Season), row.season},
				{"ep_from", intStr(k.EpisodeFrom), row.from},
				{"ep_to", intStr(k.EpisodeTo), row.to},
				{"air_date", air, row.air},
				{"year", intStr(k.Year), row.year},
				{"is_pack", pack, row.pack},
				{"country", k.Country, row.country},
				{"name_fold", strings.TrimSpace(k.NameFold), row.fold},
			}
			for _, c := range checks {
				if c.got != c.want {
					t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
				}
			}
			if k.NameFold != "" && (k.NameFold[0] != ' ' || k.NameFold[len(k.NameFold)-1] != ' ') {
				t.Errorf("NameFold %q is not space-padded", k.NameFold)
			}
			if k.Version != Version || k.ProfileHash != p.Hash || p.Hash == "" {
				t.Errorf("Version/ProfileHash not stamped: %d %q", k.Version, k.ProfileHash)
			}
			if got.Raw != row.raw {
				t.Errorf("Raw = %q, want passthrough of %q", got.Raw, row.raw)
			}
			if got.OK && got.Reason != "" {
				t.Errorf("Reason = %q on ok title, want empty", got.Reason)
			}
			if !got.OK && got.Reason == "" {
				t.Errorf("Reason is empty on unplaced title")
			}
		})
	}
}

func TestFold(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Rock & Roll", "rock and roll"},
		{"Rock&Roll", "rock and roll"},
		{"Marlowe's Kitchen", "marlowes kitchen"},
		{"Marlowe\xe2\x80\x99s Kitchen", "marlowes kitchen"},
		{"S.W.A.L.K.", "swalk"},
		{"The Cobbler's Daughter", "cobblers daughter"},
		{"The  Salt   Road", "salt road"},
		{"The", "the"},
		{"Theatre Nights", "theatre nights"},
		{"\xc3\x89lo\xc3\xafse et Marc", "eloise et marc"},
		{"Cr\xc3\xa8me Br\xc3\xbbl\xc3\xa9e: \xc3\x87a Va?", "creme brulee ca va"},
		{"Match Night 2026-27", "match night 2026 27"},
		{"100% Heron", "100 heron"},
		{"  ", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := Fold(tt.in); got != tt.want {
			t.Errorf("Fold(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRenderRules(t *testing.T) {
	p := testProfile(t, nil)
	both := Parse(model.Release{RawTitle: "Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]", CategoryName: "Soaps", Type: "HD1080p"}, p)
	oneOff := Parse(model.Release{RawTitle: "Cinder Hollow (1977) mkv", Type: "SD"}, p)
	tests := []struct {
		name   string
		p      Parsed
		form   model.FormSet
		echo   string
		want   string
		wantOK bool
	}{
		{"echo name", both, model.FormStandard, "Harbour Lights (AU)", "Harbour.Lights.AU.S12E34.1080p.HDTV.h264-EXAMPLEGRP", true},
		{"echo only punctuation", both, model.FormStandard, "!!!", "", false},
		{"form not in set", oneOff, model.FormStandard, "", "", false},
		{"two bits", both, model.FormStandard | model.FormDaily, "", "", false},
		{"no bits", both, 0, "", "", false},
		{"hostile echo", both, model.FormDaily, "Caf\xc3\xa9/\"x\"\x00 Ni\xc3\xb1o", "Cafe.x.Nino.2026.11.29.1080p.HDTV.h264-EXAMPLEGRP", true},
	}
	for _, tt := range tests {
		got, ok := Render(tt.p, tt.form, tt.echo)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("%s: Render = %q, %v; want %q, %v", tt.name, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestPartAsEpisode(t *testing.T) {
	r := model.Release{RawTitle: "Northern Skies - Part 2 (2026) [540p mp4]", Type: "SD"}
	p := testProfile(t, func(s *config.Site) { s.PartAsEpisode = true })
	got := Parse(r, p)
	k := got.Keys()
	if k.Forms != model.FormStandard || intStr(k.Season) != "1" || intStr(k.EpisodeFrom) != "2" || intStr(k.EpisodeTo) != "2" {
		t.Fatalf("keys = %+v", k)
	}
	if s, ok := Render(got, model.FormStandard, ""); !ok || s != "Northern.Skies.S01E02.540p.HDTV.h264-EXAMPLEGRP" {
		t.Errorf("Render = %q, %v", s, ok)
	}
}

func TestProfileHash(t *testing.T) {
	base := testProfile(t, nil)
	if again := testProfile(t, nil); again.Hash != base.Hash {
		t.Error("hash is not stable")
	}
	changes := map[string]func(*config.Site){
		"group":   func(s *config.Site) { s.ReleaseGroup = "OTHER" },
		"strip":   func(s *config.Site) { s.TitleStrip = []string{"^X"} },
		"country": func(s *config.Site) { s.CountryTags = []string{"AU"} },
		"part":    func(s *config.Site) { s.PartAsEpisode = true },
		"daily":   func(s *config.Site) { s.DailyCategories = []string{"News"} },
	}
	for name, mod := range changes {
		if h := testProfile(t, mod).Hash; h == base.Hash {
			t.Errorf("changing %s did not change the hash", name)
		}
	}
	for _, mode := range []string{"trusted", "swapped"} {
		if h := testProfile(t, func(s *config.Site) { s.FlagLabels = mode }).Hash; h != base.Hash {
			t.Errorf("flag label mode %q changed the profile hash", mode)
		}
	}
	if _, err := ProfileFromConfig(config.Site{TitleStrip: []string{"("}}); err == nil {
		t.Error("bad title_strip regexp accepted")
	}
}

// TestCorpus parses a private TSV (id, type, category id, title) named by CORPUS. It reports how
// many titles parse and lists the rest. It is skipped when CORPUS is not set.
func TestCorpus(t *testing.T) {
	path := os.Getenv("CORPUS")
	if path == "" {
		t.Skip("CORPUS not set")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := testProfile(t, nil)
	var total, parsed int
	var failed []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		c := strings.Split(sc.Text(), "\t")
		if len(c) < 4 {
			continue
		}
		total++
		got := Parse(model.Release{RawTitle: c[3], Type: c[1]}, p)
		if got.OK {
			parsed++
			for _, f := range Ordered(got.Forms) {
				if _, ok := Render(got, f, ""); !ok {
					t.Errorf("%q: form %s does not render", c[3], FormName(f))
				}
			}
		} else {
			failed = append(failed, c[3])
		}
	}
	t.Logf("corpus: %d of %d titles parse", parsed, total)
	for _, s := range failed {
		t.Logf("not parsed: %s", s)
	}
}

func FuzzParse(f *testing.F) {
	for _, row := range []string{
		"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]",
		"Memory Masters - s08e21-25 (04-MAY-2026 - 08-MAY-2026) [576p mkv subs]",
		"Reef Patrol - Series 2 (2023) [mp4] [CA] **REPACK--SEE NOTE**",
		"Night Quiz [540p mp4]",
		"PIN3 Wild Orchard (2014) [720p subs mp4]",
		"S99999E99999-E0 (99 Sept 99999)",
		"(((( [[[[ ** - - Part 9",
	} {
		f.Add(row, "Sport", "HD720p")
	}
	p := testProfile(f, nil)
	f.Fuzz(func(t *testing.T, raw, cat, typ string) {
		got := Parse(model.Release{RawTitle: raw, CategoryName: cat, Type: typ}, p)
		k := got.Keys()
		if got.Raw != raw {
			t.Fatalf("Raw changed")
		}
		if !got.OK && k.Forms != 0 {
			t.Fatalf("not ok but forms %b", k.Forms)
		}
		if got.OK && k.Forms == 0 {
			t.Fatalf("ok but no forms")
		}
		if !got.OK && got.Reason == "" {
			t.Fatalf("not ok but empty Reason: %q", raw)
		}
		if got.OK && got.Reason != "" {
			t.Fatalf("ok but Reason = %q: %q", got.Reason, raw)
		}
		for _, form := range Ordered(k.Forms) {
			if _, ok := Render(got, form, ""); !ok {
				t.Fatalf("form %s listed but does not render: %q", FormName(form), raw)
			}
		}
		if k.NameFold != "" && (!strings.HasPrefix(k.NameFold, " ") || !strings.HasSuffix(k.NameFold, " ")) {
			t.Fatalf("NameFold %q not padded", k.NameFold)
		}
		if k.AirDate != nil && !k.AirDate.Valid() {
			t.Fatalf("invalid air date %v", k.AirDate)
		}
	})
}

func FuzzRender(f *testing.F) {
	f.Add("Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]", "Harbour Lights (AU)", uint8(1))
	f.Add("Cinder Hollow (1977) mkv", "", uint8(8))
	f.Add("Reef Patrol - Series 2 (2023)", "\x00\xc3\xa9/..//", uint8(4))
	p := testProfile(f, nil)
	f.Fuzz(func(t *testing.T, raw, name string, form uint8) {
		got := Parse(model.Release{RawTitle: raw, Type: "SD"}, p)
		s, ok := Render(got, model.FormSet(form), name)
		if !ok {
			if s != "" {
				t.Fatalf("not ok but %q", s)
			}
			return
		}
		if s == "" || strings.Contains(s, "..") || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "-") {
			t.Fatalf("badly formed %q", s)
		}
		for _, r := range s {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
			default:
				t.Fatalf("Render produced %q in %q", r, s)
			}
		}
	})
}

func TestPackTypeComesFromConfig(t *testing.T) {
	const raw = "Reef Patrol - Series 2 - Into the Fog [mp4]"
	flagged := testProfile(t, nil)
	plain := testProfile(t, func(s *config.Site) { s.Types = []config.SiteType{{Name: "SD Pack", Category: 5030}} })
	if got := Parse(model.Release{RawTitle: raw, Type: "SD Pack"}, flagged); !got.IsPack {
		t.Errorf("type flagged pack: IsPack = false, want true")
	}
	if got := Parse(model.Release{RawTitle: raw, Type: "SD Pack"}, plain); got.IsPack {
		t.Errorf("type named Pack but not flagged: IsPack = true, want false (no name-suffix rule)")
	}
	if flagged.Hash == plain.Hash {
		t.Errorf("profile hash ignores the pack flag")
	}
}

func TestParseTitleLength(t *testing.T) {
	p := testProfile(t, nil)
	const episode = " S01E02 [1080p]"
	title := strings.Repeat("x", 1024-len(episode)) + episode
	if got := Parse(model.Release{RawTitle: title, Type: "HD1080p"}, p); !got.OK {
		t.Fatalf("title at the length limit: OK=%v Reason=%q, want a placed title", got.OK, got.Reason)
	}
	title = "x" + title
	got := Parse(model.Release{RawTitle: title, Type: "HD1080p"}, p)
	if got.OK || got.Reason != "title-too-long" {
		t.Fatalf("over-limit title: OK=%v Reason=%q, want title-too-long", got.OK, got.Reason)
	}
	if got.Raw != title || got.Name != title || got.Forms != 0 || got.ProfileHash != p.Hash {
		t.Error("over-limit title should retain its raw fallback and profile but have no forms")
	}
}

func TestUnplacedReasons(t *testing.T) {
	p := testProfile(t, nil)
	tests := []struct {
		raw        string
		typ        string
		wantOK     bool
		wantReason string
	}{
		{"Harbour Lights 2013 Yearly Pack", "SD Pack", false, ReasonPackPhrase},
		{"Old Whistle Quiz (unreleased 1) VHS TV Rip (416p AC3)", "SD", false, ReasonNoMarker},
		{"S01E01 [1080p]", "HD1080p", false, ReasonEmptyName},
		{"Night Owls: Series 45 - Wraith (May 2026) [mp3]", "Radio", false, ReasonSeriesEpisodeNoDate},
		{"Night Quiz [540p mp4]", "SD", false, ReasonNoForm},
		{"Harbour Lights S12E34 (Nov 29 2026) [1080p mp4 subs]", "HD1080p", true, ""},
	}
	seen := map[string]bool{}
	for _, tt := range tests {
		got := Parse(model.Release{RawTitle: tt.raw, Type: tt.typ}, p)
		if got.OK != tt.wantOK || got.Reason != tt.wantReason {
			t.Errorf("Parse(%q): OK=%v Reason=%q; want OK=%v Reason=%q", tt.raw, got.OK, got.Reason, tt.wantOK, tt.wantReason)
		}
		if !tt.wantOK {
			if seen[got.Reason] {
				t.Errorf("duplicate reason %q", got.Reason)
			}
			seen[got.Reason] = true
		}
	}
	if len(seen) != 5 {
		t.Errorf("got %d distinct unplaced reasons, want 5", len(seen))
	}
}

func TestBareSeriesDashSuffix(t *testing.T) {
	p := testProfile(t, nil)
	tests := []struct {
		raw       string
		typ       string
		wantName  string
		wantEp    string
		wantForms model.FormSet
	}{
		{"Station Nine - Series (1982) [SD VHSRip]", "SD Pack", "Station Nine", "", model.FormOneOff},
		{"Station Nine - Series Finale (1982) [SD VHSRip]", "SD", "Station Nine", "Series Finale", model.FormOneOff},
		{"World Series of Poker (29 Nov 2026) [720p mp4]", "HD720p", "World Series of Poker", "", model.FormDaily | model.FormOneOff},
	}
	for _, tt := range tests {
		got := Parse(model.Release{RawTitle: tt.raw, Type: tt.typ}, p)
		if !got.OK || got.Name != tt.wantName || got.EpisodeTitle != tt.wantEp || got.Forms != tt.wantForms {
			t.Errorf("Parse(%q): OK=%v Name=%q EpTitle=%q Forms=%v; want OK=true Name=%q EpTitle=%q Forms=%v",
				tt.raw, got.OK, got.Name, got.EpisodeTitle, got.Forms, tt.wantName, tt.wantEp, tt.wantForms)
		}
	}
}

func TestNonLatinSeriesNames(t *testing.T) {
	p := testProfile(t, nil)

	t.Run("purely non-Latin names are unplaced and keep folded search text", func(t *testing.T) {
		tests := []struct {
			name     string
			raw      string
			typ      string
			wantFold string
		}{
			{"cyrillic", "Северная станция S01E02 (29 Nov 2026) [1080p]", "HD1080p", "северная станция"},
			{"cjk", "北の港 S03E04 [720p WEB-DL]", "HD720p", "北の港"},
			{"greek", "Βόρειος Σταθμός (1985) [SD]", "SD", "βόρειος σταθμός"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := Parse(model.Release{RawTitle: tt.raw, Type: tt.typ}, p)
				if got.OK || got.Forms != 0 || got.Reason != ReasonEmptyName {
					t.Fatalf("Parse(%q): OK=%v Forms=%v Reason=%q; want OK=false Forms=0 Reason=%q",
						tt.raw, got.OK, got.Forms, got.Reason, ReasonEmptyName)
				}
				k := got.Keys()
				if k.Forms != 0 {
					t.Errorf("Keys().Forms = %v, want 0", k.Forms)
				}
				if !strings.Contains(k.NameFold, tt.wantFold) {
					t.Errorf("Keys().NameFold = %q, want substring %q", k.NameFold, tt.wantFold)
				}
			})
		}
	})

	t.Run("mixed Latin and non-Latin name stays renderable", func(t *testing.T) {
		got := Parse(model.Release{RawTitle: "Harbour Север S01E01 [1080p]", Type: "HD1080p"}, p)
		if !got.OK || got.Forms != model.FormStandard {
			t.Fatalf("Parse: OK=%v Forms=%v, want OK=true FormStandard", got.OK, got.Forms)
		}
		rendered, ok := Render(got, model.FormStandard, "")
		if !ok || rendered != "Harbour.S01E01.1080p.HDTV.h264-EXAMPLEGRP" {
			t.Fatalf("Render = %q, %v", rendered, ok)
		}
	})
}
