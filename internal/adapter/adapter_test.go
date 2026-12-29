package adapter

import "testing"

func TestReleaseInfoURLBasePath(t *testing.T) {
	const base = "https://tracker.example.invalid/community/?view=list#feed"
	const want = "https://tracker.example.invalid/community/torrents/9"
	if got := ReleaseInfoURL(base, "", 9); got != want {
		t.Errorf("canonical info link = %q, want %q", got, want)
	}
}

func TestParseSize(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"4.14 GiB", 4445291151, true},
		{"766.39 MiB", 803618161, true},
		{"1004.7 MiB", 1053504307, true},
		{"2.82 TiB", 3100622790328, true},
		{"10 bytes", 10, true},
		{"0 B", 0, true},
		{"9223372036854774784 B", 9223372036854774784, true}, // largest float64 below 2^63
		{"4.14GiB", 0, false},
		{"-1 GiB", 0, false},
		{"3 parsecs", 0, false},
		{"NaN GiB", 0, false},
		{"Inf GiB", 0, false},
		{"+Inf GiB", 0, false},
		{"8388608 TiB", 0, false}, // scales to exactly 2^63 bytes
		{"1e20 GiB", 0, false},
	}
	for _, c := range cases {
		got, err := ParseSize(c.in)
		if (err == nil) != c.ok || (c.ok && got != c.want) {
			t.Errorf("ParseSize(%q) = %d, %v; want %d, ok=%v", c.in, got, err, c.want, c.ok)
		}
	}
}
