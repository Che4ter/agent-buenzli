package setup_test

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fixOf(t *testing.T, d setup.Detector, p setup.Probe) string {
	t.Helper()
	res, err := d(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	return res.Vars["fix"]
}

// The command the item prints is one the binary runs: in the project it speaks of it makes the
// branch, and the item then waits for the merge or, for an offer inside the range, is silent.
func TestRefreshAdviceMakesTheBranch(t *testing.T) {
	playbook := filepath.Join(t.TempDir(), "playbook")
	refreshtest.Git(t, filepath.Dir(playbook), "init", "-q", "-b", "main", playbook)
	refreshtest.Git(t, playbook, "config", "user.name", "Playbook")
	refreshtest.Git(t, playbook, "config", "user.email", "playbook@example.com")
	for _, tag := range []string{"v0.12.0", "v0.13.0", "v0.14.0"} {
		write(t, filepath.Join(playbook, "stacks", "android", "rules", "a.md"), "# A "+tag+"\n")
		write(t, filepath.Join(playbook, "CHANGELOG.md"), "# Changelog\n\n## "+tag+"\n")
		refreshtest.Git(t, playbook, "add", "-A")
		refreshtest.Git(t, playbook, "commit", "-q", "-m", tag)
		refreshtest.Git(t, playbook, "tag", tag)
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("BUENZLI_CHECKOUT", "")
	for _, tt := range []struct {
		name, pin, extra string
		detect           setup.Detector
		after            string // in the fix once the branch is there; "" for no fix
	}{
		{"auto inside the range", "v0.13.0", "[refresh]\nauto = true\n", setup.DetectRulesRefresh, "waits for your merge"},
		{"offered inside the range", "v0.13.0", "", setup.DetectRulesRefresh, ""},
		{"offered below the range", "v0.12.0", "", setup.DetectRulesRef, "waits for your merge"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := refreshtest.Fixture(t)
			write(t, filepath.Join(root, projconfig.Name), "repo = "+strconv.Quote(playbook)+"\nref = \""+tt.pin+"\"\nstacks = [\"android\"]\ncore = false\n"+tt.extra)
			if _, err := (fetchrules.Options{}).Write(t.Context(), fetchrules.WriteRequest{Root: root, RepoBase: root}, io.Discard); err != nil {
				t.Fatal(err)
			}
			refreshtest.Git(t, root, "add", "-f", "--", projconfig.Name, ".claude")
			refreshtest.Git(t, root, "commit", "-q", "-m", "project", "--", projconfig.Name, ".claude")
			p := setup.RootProbe(root, "0.14.0")
			args := printedArgs(t, fixOf(t, tt.detect, p), root)
			var out, errOut strings.Builder
			o := refresh.Options{Version: "0.14.0", TempDir: t.TempDir()}
			if code := o.Main(t.Context(), args, &out, &errOut); code != 0 {
				t.Fatalf("Main(%q) = %d, stderr %q, want 0", args, code, errOut.String())
			}
			refreshtest.Git(t, root, "rev-parse", "--verify", "-q", "refs/heads/buenzli/refresh-v0.14.0")
			if fix := fixOf(t, tt.detect, p); !strings.Contains(fix, tt.after) || tt.after == "" && fix != "" {
				t.Errorf("fix after the refresh = %q, want %q", fix, tt.after)
			}
		})
	}
}

// printedArgs is the arguments of `refresh` in the command that fix prints, which ends at ":"
// or " and ", with root for {root}.
func printedArgs(t *testing.T, fix, root string) []string {
	t.Helper()
	_, command, found := strings.Cut(fix, "{buenzli} ")
	command, _, _ = strings.Cut(command, ":")
	command, _, _ = strings.Cut(command, " and ")
	args := strings.Fields(command)
	if !found || len(args) == 0 || args[0] != "refresh" {
		t.Fatalf("fix = %q, want it to print {buenzli} refresh", fix)
	}
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], "{root}", root)
	}
	return args[1:]
}
