package denycommit

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// lines is the texts of the errors that decode reads from data, each with its way to the crate.
func lines(data string) []string {
	var out []string
	for _, e := range decode([]byte(data)).errors {
		line := e.text
		if e.through != "" {
			line += ", through " + e.through
		}
		out = append(out, line)
	}
	return out
}

func wantLines(t *testing.T, data string, want ...string) {
	t.Helper()
	if diff := cmp.Diff(want, lines(data)); diff != "" {
		t.Errorf("decode (-want +got):\n%s", diff)
	}
}

// The files in testdata are what cargo-deny 0.22.3 printed: errors.jsonl for a workspace of path
// dependencies with a banned crate, a license that is not allowed, a crate in two versions and one
// without a license; build.jsonl for a denied feature, scripts and executables in a crate, and two
// workspace dependencies that nothing uses.
func TestDecodeRealOutput(t *testing.T) {
	for name, want := range map[string][]string{
		"errors.jsonl": {
			"banned: crate 'evil = 1.0.0' is explicitly banned (reason: not maintained), through app > mid",
			"duplicate: found 2 duplicate entries for crate 'multi' (1.0.0, 2.0.0)",
			"rejected: evil 1.0.0: failed to satisfy license requirements (WTFPL: license is not explicitly allowed), through app > mid",
			"unlicensed: multi = 2.0.0 is unlicensed, through app > mid",
		},
		"build.jsonl": {
			"denied-by-extension: w 1.0.0: path disallowed by extension (path = '$crate/a.sh'), through app",
			"denied-by-extension: w 1.0.0: path disallowed by extension (path = '$crate/b.sh'), through app",
			"detected-executable: w 1.0.0: detected executable (path = '$crate/bina'), through app",
			"detected-executable: w 1.0.0: detected executable (path = '$crate/binb'), through app",
			"feature-banned: feature 'bad' for crate 'w = 1.0.0' is explicitly denied, through app",
			"unused-workspace-dependency: workspace dependency is declared, but unused (u1)",
			"unused-workspace-dependency: workspace dependency is declared, but unused (u2)",
		},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			wantLines(t, string(data), want...)
			if !decode(data).finished {
				t.Error("finished = false, want true")
			}
			// cargo-deny runs its checks in parallel: the order of its lines says nothing.
			turned := strings.SplitAfter(string(data), "\n")
			slices.Reverse(turned)
			wantLines(t, strings.Join(turned, ""), want...)
		})
	}
}

func TestDecodeSource(t *testing.T) {
	const line = `{"fields":{"code":"source-not-allowed","graphs":[{"Krate":{"name":"f","version":"2.0.1"},"parents":[{"Krate":{"name":"e","version":"1.0.0"},"parents":[{"Krate":{"name":"d","version":"1.0.0"},"parents":[{"Krate":{"name":"c","version":"1.0.0"},"parents":[{"Krate":{"name":"b","version":"1.0.0"},"parents":[{"Krate":{"kind":"dev","name":"a","version":"0.1.0"}}]}]}]}]}]}],"labels":[{"column":14,"line":1,"message":"source","span":"git+https://example.com/f"}],"message":"detected 'git' source not explicitly allowed","severity":"error"},"type":"diagnostic"}`
	wantLines(t, line+"\n"+line+"\n", "source-not-allowed: f 2.0.1: detected 'git' source not explicitly allowed (git+https://example.com/f), through a > b > c > d > e")
}

// TestErrorsStayApart: two errors are one only when all that cargo-deny says of them is the same.
func TestErrorsStayApart(t *testing.T) {
	license := func(name string) string {
		return diagnostic("error", "rejected", name, "failed to satisfy license requirements")
	}
	wantLines(t, license("license")+license("fail")+license("license"),
		"rejected: fail 1.0.0: failed to satisfy license requirements",
		"rejected: license 1.0.0: failed to satisfy license requirements")

	long := strings.Repeat("x", maxText)
	got := decode([]byte(diagnostic("error", "unlicensed", "a", long+"1") + diagnostic("error", "unlicensed", "a", long+"2"))).errors
	if len(got) != 2 || got[0].id == got[1].id {
		t.Errorf("two errors that differ after the cut: %+v, want two with an id of their own", got)
	}
}
