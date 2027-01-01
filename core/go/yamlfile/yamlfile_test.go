package yamlfile

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

func TestDecode(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       any
	}{
		{"nothing", "", nil},
		{"a comment", "# a\n", nil},
		{"folded", "a: >-\n  b\n  c\n\n  d\n", map[string]any{"a": "b c\nd"}},
		{"literal", "a: |\n  b\n  c\n", map[string]any{"a": "b\nc\n"}},
		{"alias", "a: &x [b]\nc: *x\n", map[string]any{"a": []any{"b"}, "c": []any{"b"}}},
		{"first document", "a: 1\n---\nb: 2\n", map[string]any{"a": 1}},
		{"json", `{"a": ["b"]}`, map[string]any{"a": []any{"b"}}},
		{"byte order mark and CRLF", "\xef\xbb\xbfa: b\r\n", map[string]any{"a": "b"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got any
			if err := Decode([]byte(tt.text), &got); err != nil {
				t.Fatalf("Decode(%q): %v", tt.text, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Decode(%q) (-want +got):\n%s", tt.text, diff)
			}
		})
	}
}

// A text from somebody else's repository ends in an error soon, whatever it holds.
func TestDecodeRefuses(t *testing.T) {
	bomb := "a: &a [x, x, x, x, x, x, x, x, x]\n"
	for c := 'b'; c <= 'j'; c++ {
		prev := "*" + string(c-1)
		bomb += string(c) + ": &" + string(c) + " [" + strings.Repeat(prev+", ", 8) + prev + "]\n"
	}
	fill := func(s string) string { return strings.Repeat(s, MaxBytes/len(s)) }
	for _, tt := range []struct {
		name, text string
		want       errkind.Kind
	}{
		{"too large", fill("a") + "bc", errkind.TooLarge},
		{"not YAML", "a: [b\n", errkind.Decode},
		{"a key twice", "a: 1\na: 2\n", errkind.Decode},
		{"open lists", fill("["), errkind.Decode},
		{"open maps", fill("{a: "), errkind.Decode},
		{"items in items", fill("- "), errkind.Decode},
		{"aliases of aliases", bomb, errkind.Decode},
	} {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			var got any
			err := Decode([]byte(tt.text), &got)
			if errkind.Of(err) != tt.want {
				t.Errorf("Decode = %.200v, want kind %s", err, tt.want)
			}
			var syntax *SyntaxError
			if tt.want == errkind.Decode && !errors.As(err, &syntax) {
				t.Errorf("Decode = %T, want *SyntaxError", err)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("Decode took %v", d)
			}
		})
	}
}

// The largest texts that are read.
func BenchmarkDecode(b *testing.B) {
	for name, item := range map[string]string{"items": "- a\n", "flow": "a,", "anchors": "- &a b\n", "blocks": "- |\n  a\n"} {
		text := strings.Repeat(item, MaxBytes/len(item)-1)
		if name == "flow" {
			text = "[" + text + "]"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var got any
				if err := Decode([]byte(text), &got); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
