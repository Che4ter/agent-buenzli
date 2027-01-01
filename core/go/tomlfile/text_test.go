package tomlfile

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		`"plain"`:                     `"plain"`,
		`"it's \"so\"\t"`:             `"it's \"so\"\t"`,
		`"é"`:                         `"é"`,
		`true`:                        `true`,
		`-3`:                          `-3`,
		`0.5`:                         `0.5`,
		`1.0`:                         `1.0`,
		`1e30`:                        `1e+30`,
		`-inf`:                        `-inf`,
		`inf`:                         `inf`,
		`nan`:                         `nan`,
		`["a", 1, [false]]`:           `["a", 1, [false]]`,
		`{b = 1, "a c" = "x"}`:        `{"a c" = "x", b = 1}`,
		`2026-12-31`:                  `2026-12-31`,
		`07:32:00`:                    `07:32:00`,
		`2026-12-31T07:32:00.5`:       `2026-12-31T07:32:00.5`,
		`2026-12-31T07:32:00Z`:        `2026-12-31T07:32:00Z`,
		`2026-12-31T07:32:00.5-01:30`: `2026-12-31T07:32:00.5-01:30`,
	} {
		t.Run(in, func(t *testing.T) {
			var doc map[string]any
			if _, err := toml.Decode("v = "+in, &doc); err != nil {
				t.Fatal(err)
			}
			if got := Text(doc["v"]); got != want {
				t.Errorf("Text(%s) = %s, want %s", in, got, want)
			}
		})
	}
	if got := Text(nil); got != "nothing" {
		t.Errorf("Text(nil) = %s, want nothing", got)
	}
	if got := Text(strings.Repeat("x", 3000)); len(got) != maxTextRunes+len(" ...") || !strings.HasSuffix(got, " ...") {
		t.Errorf("Text of 3000 characters has %d bytes, want %d and the mark of a cut", len(got), maxTextRunes+4)
	}
}
