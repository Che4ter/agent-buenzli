package pycompat

import (
	"fmt"
	"testing"
)

func TestJSONStringMatchesPythonEnsureAscii(t *testing.T) {
	for in, want := range map[string]string{
		"plain":      "\"plain\"",
		"a\"b\\c\n":  "\"a\\\"b\\\\c\\n\"",
		"\x7f":       "\"\\u007f\"",
		"\u00e9":     "\"\\u00e9\"",
		"\U0001F600": "\"\\ud83d\\ude00\"",
		"\xff":       "\"\\udcff\"",
		"\x01":       "\"\\u0001\"",
	} {
		t.Run(fmt.Sprintf("%q", in), func(t *testing.T) {
			if got := JSONString(in); got != want {
				t.Errorf("JSONString(%q) = %s, want %s", in, got, want)
			}
		})
	}
}

// TestReplaceLikePython pins what Python's bytes.decode("utf-8", errors="replace") gave in 0.4.0
// (Unicode's "substitution of maximal subparts": one U+FFFD per maximal ill-formed subpart).
func TestReplaceLikePython(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"truncated 3-byte", []byte("a\xe2\x82"), "a�"},
		{"truncated lead only", []byte("a\xe2"), "a�"},
		{"truncated 4-byte", []byte("\xf0\x9f\x98"), "�"},
		{"overlong 2-byte C0", []byte("\xc0\x80"), "��"},
		{"overlong 2-byte C1", []byte("\xc1\xbf"), "��"},
		{"overlong 3-byte", []byte("\xe0\x80\x80"), "���"},
		{"overlong 4-byte", []byte("\xf0\x80\x80\x80"), "����"},
		{"surrogate low end", []byte("\xed\xa0\x80"), "���"},
		{"surrogate high end", []byte("\xed\xbf\xbf"), "���"},
		{"above U+10FFFF", []byte("\xf4\x90\x80\x80"), "����"},
		{"never valid", []byte("\xff\xfe"), "��"},
		{"five-byte form", []byte("\xf8\x88\x80\x80\x80"), "�����"},
		{"lone continuation", []byte("\x80"), "�"},
		{"valid text unchanged", []byte("ok\xe2\x82\xacend"), "ok€end"},
		{"truncated then valid", []byte("\xe2\x82\xe2\x82\xac"), "�€"},
		{"valid then truncated", []byte("\xf0\x9f\x98\x80\xf0\x9f"), "\U0001F600�"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q", c.in), func(t *testing.T) {
			if got := DecodeReplace(c.in); got != c.want {
				t.Errorf("%s: %q decodes to %q, want %q", c.name, c.in, got, c.want)
			}
		})
	}
}

func TestUniversalNewlines(t *testing.T) {
	if got := UniversalNewlines("a\r\nb\rc\nd\r\r\ne"); got != "a\nb\nc\nd\n\ne" {
		t.Errorf("got %q", got)
	}
}
