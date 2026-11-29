package normalise

import (
	"strings"
	"unicode"
)

// diacritics maps accented Latin letters to their plain form. Upper-case keys are added at start-up
// with the first letter capitalised. The table covers Latin-1 and Latin Extended-A, which is what
// UK and Irish listings carry.
var diacritics = func() map[rune]string {
	groups := map[string]string{
		"a":  "àáâãäåāăą",
		"c":  "çćĉċč",
		"d":  "ďđ",
		"e":  "èéêëēĕėęě",
		"g":  "ĝğġģ",
		"h":  "ĥħ",
		"i":  "ìíîïĩīĭįı",
		"j":  "ĵ",
		"k":  "ķ",
		"l":  "ĺļľŀł",
		"n":  "ñńņňŉ",
		"o":  "òóôõöøōŏő",
		"r":  "ŕŗř",
		"s":  "śŝşš",
		"t":  "ţťŧ",
		"u":  "ùúûüũūŭůűų",
		"w":  "ŵ",
		"y":  "ýÿŷ",
		"z":  "źżž",
		"ae": "æ",
		"oe": "œ",
		"ss": "ß",
		"th": "þ",
	}
	m := map[rune]string{'ð': "d"}
	for plain, chars := range groups {
		for _, r := range chars {
			m[r] = plain
		}
	}
	upper := map[rune]string{}
	for r, plain := range m {
		if u := unicode.ToUpper(r); u != r {
			upper[u] = strings.ToUpper(plain[:1]) + plain[1:]
		}
	}
	for r, plain := range upper {
		m[r] = plain
	}
	return m
}()

// stripDiacritics replaces accented letters with plain ones, keeping case.
func stripDiacritics(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if plain, ok := diacritics[r]; ok {
			b.WriteString(plain)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isApostrophe(r rune) bool { return strings.ContainsRune("'`‘’´", r) }

// Fold reduces a title or query to its search form: lower case, diacritics removed, "&" to "and",
// apostrophes and full stops removed, other punctuation to spaces, a leading "the" dropped and
// spaces collapsed. The result is not padded; Keys pads it.
func Fold(s string) string {
	s = stripDiacritics(strings.ToLower(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString(" and ")
		case r == '.' || isApostrophe(r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	words := strings.Fields(b.String())
	if len(words) > 1 && words[0] == "the" {
		words = words[1:]
	}
	return strings.Join(words, " ")
}

// pad wraps a folded string in spaces so a token matches whole words only. It returns "" for "".
func pad(folded string) string {
	if folded == "" {
		return ""
	}
	return " " + folded + " "
}
