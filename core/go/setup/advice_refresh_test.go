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

// newPlaybook is a playbook of the stack android with the tags v0.14.0 to v0.16.0, and an empty cache.
func newPlaybook(t *testing.T) string {
	t.Helper()
	playbook := filepath.Join(t.TempDir(), "playbook")
	refreshtest.Git(t, filepath.Dir(playbook), "init", "-q", "-b", "main", playbook)
	refreshtest.Git(t, playbook, "config", "user.name", "Playbook")
	refreshtest.Git(t, playbook, "config", "user.email", "playbook@example.com")
	for _, tag := range []string{"v0.14.0", "v0.15.0", "v0.16.0"} {
		write(t, filepath.Join(playbook, "stacks", "android", "rules", "a.md"), "# A "+tag+"\n")
		write(t, filepath.Join(playbook, "CHANGELOG.md"), "# Changelog\n\n## "+tag+"\n")
		refreshtest.Git(t, playbook, "add", "-A")
		refreshtest.Git(t, playbook, "commit", "-q", "-m", tag)
		refreshtest.Git(t, playbook, "tag", tag)
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("BUENZLI_CHECKOUT", "")
	return playbook
}

// newProject is a repository with a committed project that pins playbook at pin.
func newProject(t *testing.T, playbook, pin, extra string) string {
	t.Helper()
	root := refreshtest.Fixture(t)
	write(t, filepath.Join(root, projconfig.Name), "repo = "+strconv.Quote(playbook)+"\nref = \""+pin+"\"\nstacks = [\"android\"]\ncore = false\n"+extra)
	if _, err := (fetchrules.Options{}).Write(t.Context(), fetchrules.WriteRequest{Root: root, RepoBase: root}, io.Discard); err != nil {
		t.Fatal(err)
	}
	commitProject(t, root)
	return root
}

func commitProject(t *testing.T, root string) {
	t.Helper()
	refreshtest.Git(t, root, "add", "-f", "--", projconfig.Name, ".claude")
	refreshtest.Git(t, root, "commit", "-q", "-m", "project", "--", projconfig.Name, ".claude")
}

// The command the item prints is one the binary runs: in the project it speaks of it makes the
// branch, and the item then waits for the merge or, for an offer inside the range, is silent.
func TestRefreshAdviceMakesTheBranch(t *testing.T) {
	playbook := newPlaybook(t)
	for _, tt := range []struct {
		name, pin, extra string
		detect           setup.Detector
		after            string // in the fix once the branch is there; "" for no fix
	}{
		{"auto inside the range", "v0.15.0", "[refresh]\nauto = true\n", setup.DetectRulesRefresh, "waits for your merge"},
		{"offered inside the range", "v0.15.0", "", setup.DetectRulesRefresh, ""},
		{"offered below the range", "v0.14.0", "", setup.DetectRulesRef, "waits for your merge"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := newProject(t, playbook, tt.pin, tt.extra)
			p := setup.RootProbe(root, "0.16.0")
			args := printedArgs(t, fixOf(t, tt.detect, p), root)
			var out, errOut strings.Builder
			o := refresh.Options{Version: "0.16.0", TempDir: t.TempDir()}
			if code := o.Main(t.Context(), args, &out, &errOut); code != 0 {
				t.Fatalf("Main(%q) = %d, stderr %q, want 0", args, code, errOut.String())
			}
			refreshtest.Git(t, root, "rev-parse", "--verify", "-q", "refs/heads/buenzli/refresh-v0.16.0")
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

// In each state of the plan the item and the command agree: an item that names the command at once
// speaks of one that makes the branch, and one that does not, of one that refuses for that reason.
func TestItemAndCommandAgree(t *testing.T) {
	const branch = "buenzli/refresh-v0.16.0"
	playbook := newPlaybook(t)
	git := func(args ...string) func(*testing.T, string) {
		return func(t *testing.T, root string) { t.Helper(); refreshtest.Git(t, root, args...) }
	}
	edit := func(old, text string) func(*testing.T, string) {
		return func(t *testing.T, root string) {
			t.Helper()
			path := filepath.Join(root, projconfig.Name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			write(t, path, strings.Replace(string(data), old, text, 1))
		}
	}
	const line, odd = "ref = \"v0.14.0\"", "ref = \"\"\"v0.14.0\"\"\""
	const named = "Run {buenzli} refresh --root {root}"
	for _, tt := range []struct {
		name    string
		prepare func(*testing.T, string)
		fix     string                   // in the item's fix
		code    int                      // of the command
		stderr  string                   // in what it says
		remedy  func(*testing.T, string) // what the fix names; the command works after it, nil: not tried
	}{
		{name: "ready", prepare: func(*testing.T, string) {}, fix: named},
		{name: "ready, the pin rewritten in a form the command does not edit, not committed", prepare: edit(line, odd), fix: named},
		{"by hand", func(t *testing.T, root string) { edit(line, odd)(t, root); commitProject(t, root) },
			"cannot do it here: buenzli.toml: `ref` is not written as one line", 1, "`ref` is not written as one line",
			func(t *testing.T, root string) { edit(odd, line)(t, root); commitProject(t, root) }},
		{"waiting", func(t *testing.T, root string) { refreshtest.CommitBranch(t, root, branch) },
			"waits for your merge", 1, "is there already", nil},
		{"merged into another branch", func(t *testing.T, root string) {
			refreshtest.Git(t, root, "checkout", "-q", "-b", "work")
			refreshtest.Git(t, root, "update-ref", "refs/heads/main", refreshtest.CommitBranch(t, root, branch))
		}, "is merged into main already", 1, "it is merged into main", nil},
		{"left over", func(t *testing.T, root string) {
			refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, branch))
		}, "delete the branch with `git branch -d " + branch + "` (never -D), then on the remote, and run {buenzli} refresh", 1,
			"this branch holds its commit, but the pin here is older", git("branch", "-q", "-d", branch)},
		{"blocked", git("branch", "buenzli"), "refs/heads/buenzli keeps Git from making the branch", 1, "refs/heads/buenzli is in the way",
			git("branch", "-m", "buenzli", "other-name")},
		{"not in HEAD", func(t *testing.T, root string) {
			refreshtest.Git(t, root, "rm", "-q", "--cached", projconfig.Name)
			refreshtest.Git(t, root, "commit", "-q", "-m", "no pin")
		}, "is not committed yet", 1, "HEAD holds no agent-buenzli pin", commitProject},
		// The command moves what HEAD holds and its report names the file; the item leaves the choice to
		// the user.
		{name: "another pin in HEAD", prepare: edit("v0.14.0", "v0.14.1"), fix: "is an uncommitted change of buenzli.toml, HEAD holds v0.14.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := newProject(t, playbook, "v0.14.0", "")
			tt.prepare(t, root)
			p := setup.RootProbe(root, "0.16.0")
			if fix := fixOf(t, setup.DetectRulesRef, p); !strings.Contains(fix, tt.fix) || strings.Contains(fix, named) && tt.code != 0 {
				t.Errorf("fix = %q, want %q, and the command at once only where it works", fix, tt.fix)
			}
			o := refresh.Options{Version: "0.16.0", TempDir: t.TempDir()}
			var out, errOut strings.Builder
			if code := o.Main(t.Context(), []string{"--root", root}, &out, &errOut); code != tt.code || !strings.Contains(errOut.String(), tt.stderr) {
				t.Errorf("Main = %d, stderr %q, want %d and %q", code, errOut.String(), tt.code, tt.stderr)
			}
			if tt.remedy == nil {
				return
			}
			tt.remedy(t, root)
			if fix := fixOf(t, setup.DetectRulesRef, p); !strings.Contains(fix, named) {
				t.Errorf("fix after the remedy = %q, want %q", fix, named)
			}
			if code := o.Main(t.Context(), []string{"--root", root}, &out, &errOut); code != 0 {
				t.Errorf("Main after the remedy = %d, stderr %q, want 0", code, errOut.String())
			}
		})
	}
}
