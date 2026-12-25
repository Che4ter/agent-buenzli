package fetchrules

import (
	"context"
	"strings"
	"testing"
)

// TestRefreshTable: [refresh] is validated by Load like the other tables and read alone by
// RefreshAuto.
func TestRefreshTable(t *testing.T) {
	cases := []struct {
		name, text string
		auto       bool
		refusal    string
	}{
		{name: "absent", text: ""},
		{name: "empty table", text: "[refresh]\n"},
		{name: "true", text: "[refresh]\nauto = true\n", auto: true},
		{name: "false", text: "[refresh]\nauto = false\n"},
		{name: "a string", text: "[refresh]\nauto = \"true\"\n", refusal: "buenzli.toml: [refresh]: auto must be true or false"},
		{name: "unknown key", text: "[refresh]\nauto = true\nx = 1\n", refusal: "buenzli.toml: [refresh]: unknown key(s) 'x'; allowed: auto"},
		{name: "not a table", text: "refresh = true\n", refusal: "buenzli.toml: `refresh` must be the [refresh] table"},
		{name: "unknown top key", text: "zz = 1\n[refresh]\nauto = true\n", refusal: "buenzli.toml: unknown key(s) 'zz'"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// a top-level key must stand before the first table
			text := "repo = \"r\"\nref = \"v1\"\nstacks = []\n" + c.text
			pc, err := ParseConfig([]byte(text), "buenzli.toml")
			if err != nil {
				t.Fatal(err)
			}
			auto, autoErr := pc.RefreshAuto()
			_, loadErr := pc.Validate()
			for fn, got := range map[string]error{"RefreshAuto": autoErr, "Validate": loadErr} {
				if c.refusal == "" && got != nil {
					t.Errorf("%s(%q) error = %v, want nil", fn, c.text, got)
				}
				if c.refusal != "" && (got == nil || !strings.HasPrefix(got.Error(), c.refusal)) {
					t.Errorf("%s(%q) error = %v, want %q", fn, c.text, got, c.refusal)
				}
			}
			if auto != c.auto {
				t.Errorf("RefreshAuto(%q) = %v, want %v", c.text, auto, c.auto)
			}
		})
	}
	t.Run("no file", func(t *testing.T) {
		var pc *ParsedConfig
		if auto, err := pc.RefreshAuto(); auto || err != nil {
			t.Errorf("nil.RefreshAuto() = %v, %v; want false, nil", auto, err)
		}
	})
}

// TestInitWritesRefreshOnlyFromV080: an older binary refuses the unknown table, so --init names
// it only when the version the project pins reads it.
func TestInitWritesRefreshOnlyFromV080(t *testing.T) {
	elixir := func(pin string) map[string]InitFunc {
		return map[string]InitFunc{"elixir": func(ctx context.Context, root string, requested []string) (InitPart, bool, error) {
			part, present, err := fakeElixir(true, nil)(ctx, root, requested)
			part.Pin = pin
			return part, present, err
		}}
	}
	cases := []struct {
		name, binary string
		inits        map[string]InitFunc
		want         bool
	}{
		{name: "ref 0.7.0", binary: "0.7.0"},
		{name: "ref 0.8.0", binary: "0.8.0", want: true},
		{name: "ref 0.8.0-rc.1", binary: "0.8.0-rc.1", want: true},
		{name: "ref dev", binary: "0.0.0-dev"},
		{name: "Elixir pin v0.8.0", binary: "0.7.0", inits: elixir("v0.8.0"), want: true},
		{name: "Elixir pin v0.7.0", binary: "0.8.0", inits: elixir("v0.7.0")},
		{name: "Elixir pin unknown", binary: "0.8.0", inits: elixir("")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			var out, errb strings.Builder
			o := Options{Inits: c.inits, Version: c.binary}
			if code := o.Main(t.Context(), []string{"--init", "--root", root}, &out, &errb); code != 0 {
				t.Fatalf("Main(--init) = %d, %q", code, errb.String())
			}
			got := readToml(t, root)
			if has := strings.HasSuffix(got, InitSpecComment+initRefreshComment); has != c.want {
				t.Errorf("wrote [refresh] = %v, want %v:\n%s", has, c.want, got)
			}
			if !c.want && strings.Contains(got, "refresh") {
				t.Errorf("wrote %q, want no word of refresh", got)
			}
		})
	}
}

// TestInitRefreshCommentTurnsAutoOn: the commented lines, uncommented, are accepted.
func TestInitRefreshCommentTurnsAutoOn(t *testing.T) {
	text := "repo = \"r\"\nref = \"v1\"\nstacks = []\n" + strings.ReplaceAll(initRefreshComment, "\n# ", "\n")
	pc, err := ParseConfig([]byte(text), "buenzli.toml")
	if err != nil {
		t.Fatal(err)
	}
	if auto, err := pc.RefreshAuto(); !auto || err != nil {
		t.Errorf("RefreshAuto() = %v, %v after uncommenting %q; want true", auto, err, initRefreshComment)
	}
}
