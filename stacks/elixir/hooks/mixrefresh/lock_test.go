package mixrefresh

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/google/go-cmp/cmp"
)

const (
	lockOwn   = `  "buenzli_elixir": {:git, "https://example.com/p.git", "0a1b", [tag: "v0.7.0", depth: 1, subdir: "stacks/elixir/checks"]},` + "\n"
	lockCredo = `  "credo": {:hex, :credo, "1.7.19", "cc52", [:mix], [{:bunt, "~> 1.0 or }}}} {{{{", [hex: :bunt, optional: false]}], "hexpm", "64b1"},` + "\n"
	lockJason = `  "jason": {:hex, :jason, "1.4.5", "2e3a", [:mix], [], "hexpm", "940a"},` + "\n"
)

func lockText(entries ...string) string { return "%{\n" + strings.Join(entries, "") + "}\n" }

func TestLockComparison(t *testing.T) {
	before := lockText(lockOwn, lockCredo, lockJason)
	const others = "changes other entries of mix.lock: "
	for _, tc := range []struct{ name, before, after, reason string }{
		{"nothing changed", before, before, ""},
		{"the own entry changed", before, lockText(strings.ReplaceAll(strings.ReplaceAll(lockOwn, "0.7", "0.8"), "0a1b", "2c3d"), lockCredo, lockJason), ""},
		{"the own entry is new", lockText(lockCredo), lockText(lockOwn, lockCredo), ""},
		{"the own entry is gone", before, lockText(lockCredo, lockJason), ""},
		{"CRLF before", strings.ReplaceAll(before, "\n", "\r\n"), before, ""},
		{"no comma after the last entry before", "%{\n" + lockOwn + lockCredo + strings.TrimSuffix(lockJason, ",\n") + "\n}\n", before, ""},
		{"an empty lock before", lockText(), lockText(lockOwn), ""},
		{"another changed", before, lockText(lockOwn, lockCredo, strings.Replace(lockJason, "1.4.5", "1.4.6", 1)), others + "jason"},
		{"another added", lockText(lockOwn, lockCredo), before, others + "jason"},
		{"another removed", before, lockText(lockOwn, lockCredo), others + "jason"},
		{"several, by name", lockText(lockOwn, lockJason), lockText(lockOwn, lockCredo), others + "credo, jason"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			locks := make([]map[string]string, 2)
			for i, text := range []string{tc.before, tc.after} {
				var err error
				if locks[i], err = readLock(t.Context(), refreshplan.Dir(project(t, map[string]string{mixLock: text})), newTag); err != nil {
					t.Fatalf("readLock(%q): %v", text, err)
				}
			}
			err := compareLocks(locks[0], locks[1], newTag)
			if tc.reason == "" {
				if err != nil {
					t.Errorf("compareLocks = %v, want nil", err)
				}
				return
			}
			checkRefused(t, "compareLocks", err, tc.reason, mixExs)
			if !strings.HasSuffix(err.Error(), tc.reason) {
				t.Errorf("compareLocks = %q, want it to end with %q", err, tc.reason)
			}
		})
	}

	const shape = "not written as Mix writes it"
	for _, tc := range []struct{ name, text, reason string }{
		{"a conflict marker", "%{\n<<<<<<< HEAD\n" + lockOwn + "=======\n" + lockOwn + ">>>>>>> other\n}\n", shape},
		{"empty", "", shape},
		{"one line", "%{}\n", shape},
		{"no first line", lockOwn + "}\n", shape},
		{"no last line", "%{\n" + lockOwn, shape},
		{"an entry over two lines", lockText("  \"jason\": {:hex,\n   :jason},\n"), shape},
		{"two entries on one line", lockText(strings.TrimSuffix(lockOwn, "\n") + lockJason), shape},
		{"a comment behind an entry", lockText(strings.TrimSuffix(lockJason, "\n") + " # x\n"), shape},
		{"a value that is no tuple", lockText("  \"jason\": nil,\n"), shape},
		{"another indentation", lockText("  " + lockJason), shape},
		{"text before an entry", lockText("  x" + lockJason), shape},
		{"one name twice", lockText(lockJason, lockJason), shape},
		{"an escape in a name", lockText(strings.Replace(lockJason, "jason", `j\x61son`, 1)), shape},
		{"a lone CR", lockText(strings.Replace(lockJason, "hexpm", "he\rxpm", 1)), "carriage return"},
		{"invalid UTF-8", lockText(strings.Replace(lockJason, "hexpm", "\xff", 1)), "not valid UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readLock(t.Context(), refreshplan.Dir(project(t, map[string]string{mixLock: tc.text})), newTag)
			if got != nil {
				t.Errorf("readLock = %v, want nil", got)
			}
			checkRefused(t, "readLock", err, tc.reason, mixExs)
		})
	}
	t.Run("a missing file", func(t *testing.T) {
		_, err := readLock(t.Context(), refreshplan.Dir(t.TempDir()), newTag)
		checkRefused(t, "readLock", err, "mix.lock is not in HEAD", mixExs)
	})
	t.Run("a file over the cap", func(t *testing.T) {
		_, err := readLock(t.Context(), refreshplan.Dir(project(t, map[string]string{mixLock: strings.Repeat("#", setup.MaxFileBytes+1)})), newTag)
		var r *refresh.Refused
		if err == nil || errors.As(err, &r) {
			t.Errorf("readLock = %v, want a read error", err)
		}
	})
}

func TestReadLock(t *testing.T) {
	got, err := readLock(t.Context(), refreshplan.Dir(project(t, map[string]string{mixLock: lockText(lockJason)})), newTag)
	want := map[string]string{"jason": `{:hex, :jason, "1.4.5", "2e3a", [:mix], [], "hexpm", "940a"}`}
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Errorf("readLock: error %v (-want +got):\n%s", err, diff)
	}
}

// A lock that Mix wrote: the one of the checks package.
func TestReadLockOfARealProject(t *testing.T) {
	root := filepath.Join("..", "..", "checks")
	data, err := os.ReadFile(filepath.Join(root, mixLock))
	if err != nil {
		t.Fatal(err)
	}
	got, err := readLock(t.Context(), refreshplan.Dir(root), newTag)
	if want := strings.Count(string(data), "\n") - 2; err != nil || len(got) != want || got["credo"] == "" {
		t.Errorf("readLock(checks) = %d entries, error %v, want %d with credo", len(got), err, want)
	}
}
