package fetchrules

import (
	"context"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
)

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
	pc, err := projconfig.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if auto, err := pc.RefreshAuto(); !auto || err != nil {
		t.Errorf("RefreshAuto() = %v, %v after uncommenting %q; want true", auto, err, initRefreshComment)
	}
}
