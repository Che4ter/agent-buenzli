package setup

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
)

// commitFile writes the file name of the repository at root and commits it.
func commitFile(t *testing.T, root, name, text string) {
	t.Helper()
	put(t, filepath.Join(root, name), text)
	refreshtest.Git(t, root, "add", "-f", "--", name)
	refreshtest.Git(t, root, "commit", "-q", "-m", "pin", "--", name)
}

// refreshProject is a Git repository with a committed go rules config at ref, plus extra, and a probe
// of a final binary 0.17.0 there.
func refreshProject(t *testing.T, ref, extra string) (string, Probe) {
	t.Helper()
	root := refreshtest.FixtureWith(t, map[string]string{configName: "repo = \"https://example.invalid/r.git\"\nref = \"" + ref + "\"\nstacks = [\"go\"]\n" + extra})
	p := probe(root, nil)
	p.binary = "0.17.0"
	return root, p
}

const autoOn = "[refresh]\nauto = true\n"

func TestNoRefreshOfferFromAPreRelease(t *testing.T) {
	root, p := refreshProject(t, "v0.3.1", "")
	for binary, want := range map[string]bool{"0.17.0": true, "0.17.0-rc.1": false, "0.0.0-dev": false, "nightly": false, "": false} {
		t.Run(binary, func(t *testing.T) {
			p.binary = binary // "" is the test binary's own, a dev build
			if _, got := p.Refresh(t.Context(), root, "v0.3.1"); got != want {
				t.Errorf("Refresh with binary %q = %v, want %v", binary, got, want)
			}
		})
	}
}

func TestNoRefreshOfferThatIsSureToFail(t *testing.T) {
	root, p := refreshProject(t, "v0.3.1", "")
	noConfig := refreshtest.Fixture(t)
	noGit := p
	noGit.Top = ""
	elsewhere := p
	elsewhere.Top = noConfig
	tests := []struct {
		name      string
		probe     Probe
		root, pin string
		want      bool
	}{
		{"an old pin", p, root, "v0.3.1", true},
		{"no Git", noGit, root, "v0.3.1", false},
		{"a root outside the Git top", elsewhere, root, "v0.3.1", false},
		{"no config", p, noConfig, "v0.3.1", false},
		{"the pin is the binary's", p, root, "v0.17.0", false},
		{"a newer pin", p, root, "v0.17.1", false},
		{"a pin by commit", p, root, "0123456789abcdef0123456789abcdef01234567", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, got := tt.probe.Refresh(t.Context(), tt.root, tt.pin); got != tt.want {
				t.Errorf("Refresh(%s, %q) = %v, want %v", tt.root, tt.pin, got, tt.want)
			}
		})
	}
}

// What the item says about a pin inside the supported range.
func TestRefreshInsideTheRange(t *testing.T) {
	const (
		silent  = ""
		asks    = "Ask the user one question: "
		unasked = "[refresh] auto is set: without asking first, "
		waits   = "waits for your merge"
	)
	tests := []struct {
		name, pin, extra, binary string
		branch                   bool // the refresh branch is there
		want                     string
	}{
		{name: "an older minor", pin: "v0.16.0", binary: "0.17.0", want: asks},
		{name: "an older minor with a patch", pin: "v0.16.2", binary: "0.17.1", want: asks},
		{name: "auto = false", pin: "v0.16.0", extra: "[refresh]\nauto = false\n", binary: "0.17.0", want: asks},
		{name: "an older patch", pin: "v0.17.0", binary: "0.17.1", want: silent},
		{name: "a pre-release", pin: "v0.16.0-rc.1", binary: "0.17.0", want: silent},
		{name: "the branch is there", pin: "v0.16.0", binary: "0.17.0", branch: true, want: silent},
		{name: "auto, an older minor", pin: "v0.16.0", extra: autoOn, binary: "0.17.0", want: unasked},
		{name: "auto, an older patch", pin: "v0.17.0", extra: autoOn, binary: "0.17.1", want: unasked},
		{name: "auto, a pre-release", pin: "v0.17.0-rc.2", extra: autoOn, binary: "0.17.0", want: silent},
		{name: "auto, the branch is there", pin: "v0.16.0", extra: autoOn, binary: "0.17.0", branch: true, want: waits},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, tt.extra)
			p.binary = tt.binary
			if tt.branch {
				refreshtest.CommitBranch(t, root, "buenzli/refresh-v"+tt.binary)
			}
			res := run(t, detectRulesRefresh, p)
			if fix := res.Vars["fix"]; res.Missing != (tt.want != silent) || !strings.Contains(fix, tt.want) {
				t.Errorf("detectRulesRefresh of %s = %+v, want a fix with %q", tt.pin, res, tt.want)
			}
			if res := run(t, detectRulesRef, p); res.Missing {
				t.Errorf("detectRulesRef of %s = %+v, want silence inside the range", tt.pin, res)
			}
		})
	}
}

// What the refresh command refuses is not offered as a command: the item gives the steps by hand,
// with auto too, since that setting speaks of the command.
func TestRefreshThatTheCommandRefuses(t *testing.T) {
	const (
		name    = "buenzli/refresh-v0.17.0"
		command = "{buenzli} refresh"
		hand    = "Ask the user one question: move the rules to v0.17.0? `buenzli refresh` cannot do it here: buenzli.toml: `ref` is not written as one line `ref = \"<version>\"`. On a yes, by hand: set ref = \"v0.17.0\" in buenzli.toml; "
	)
	tests := []struct {
		name, pin, extra string
		git              func(t *testing.T, root string)
		want, not        string
	}{
		{"inside the range", "v0.16.0", "", nil, hand, command},
		{"auto", "v0.16.0", autoOn, nil, hand, command},
		{"below the range", "v0.3.1", "", nil, hand, "decline command"},
		{"the branch is there", "v0.16.0", autoOn, func(t *testing.T, root string) { refreshtest.CommitBranch(t, root, name) }, "Tell the user: \"the branch " + name + " waits for your merge\".", "by hand"},
		{"the branch is merged here", "v0.15.0", "", func(t *testing.T, root string) {
			refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, name))
		}, hand, "git branch -d"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, tt.extra)
			commitFile(t, root, configName, "repo = \"r\"\n\"ref\" = \""+tt.pin+"\"\nstacks = [\"go\"]\n"+tt.extra)
			if tt.git != nil {
				tt.git(t, root)
			}
			got, ok := p.Refresh(t.Context(), root, tt.pin)
			if !ok || !strings.HasPrefix(got.Fix, tt.want) || strings.Contains(got.Fix, tt.not) {
				t.Errorf("Refresh = %q, %v; want a fix that begins %q and is without %q", got.Fix, ok, tt.want, tt.not)
			}
		})
	}
}

// A ref that keeps Git from making the branch comes before the command.
func TestRefreshWithARefInTheWay(t *testing.T) {
	const name = "buenzli/refresh-v0.17.0"
	for _, tt := range []struct {
		name string
		git  func(t *testing.T, root string)
		want []string
	}{
		{"a branch", func(t *testing.T, root string) { refreshtest.Git(t, root, "branch", "buenzli") },
			[]string{"Tell the user: \"refs/heads/buenzli keeps Git from making the branch " + name + "\". Do not run the refresh before they renamed that branch"}},
		{"a ref that cannot be read", func(t *testing.T, root string) { put(t, filepath.Join(root, ".git", "refs", "heads", "buenzli"), "") },
			[]string{"Tell the user: \"the file ", "is a ref that Git cannot read", "before they deleted that file."}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, "v0.16.0", "")
			tt.git(t, root)
			fix := run(t, detectRulesRefresh, p).Vars["fix"]
			for _, want := range tt.want {
				if !strings.Contains(fix, want) || strings.Contains(fix, "{buenzli}") {
					t.Errorf("fix = %q, want %q and no command", fix, want)
				}
			}
		})
	}
}

// Outside the range only core.rules_ref speaks.
func TestRulesRefreshSilentOutsideTheRange(t *testing.T) {
	for _, pin := range []string{"v0.15.0", "v0.18.0", "main"} {
		t.Run(pin, func(t *testing.T) {
			_, p := refreshProject(t, pin, autoOn)
			if res := run(t, detectRulesRefresh, p); res.Missing {
				t.Errorf("detectRulesRefresh of %s = %+v, want silence", pin, res)
			}
		})
	}
}

// Inside the range a linked worktree is silent, with and without auto, and no Git is started for
// it: with no git on the PATH a lookup of the branch would be logged.
func TestRefreshInsideTheRangeInALinkedWorktree(t *testing.T) {
	for name, extra := range map[string]string{"without auto": "", "auto": autoOn} {
		t.Run(name, func(t *testing.T) {
			log := logTo(t)
			main, _ := refreshProject(t, "v0.17.0", "")
			linked := filepath.Join(filepath.Dir(main), "linked")
			put(t, filepath.Join(linked, configName), "repo = \"r\"\nref = \"v0.16.0\"\nstacks = [\"go\"]\n"+extra)
			p := probe(linked, nil)
			p.binary = "0.17.0"
			t.Setenv("PATH", "")
			if res := run(t, detectRulesRefresh, p); res.Missing {
				t.Errorf("detectRulesRefresh in a linked worktree = %+v, want silence", res)
			}
			if data, err := os.ReadFile(log); err == nil {
				t.Errorf("log = %s, want none", data)
			}
		})
	}
}

// A `.git` that cannot be told apart gives no offer inside the range, and one log line; a pin
// outside it still gets its fix.
func TestRefreshWithAnUnreadableGitFile(t *testing.T) {
	log := logTo(t)
	root, p := refreshProject(t, "v0.16.0", "")
	if err := os.RemoveAll(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, ".git"), "not a git file\n")
	if res := run(t, detectRulesRefresh, p); res.Missing {
		t.Errorf("detectRulesRefresh = %+v, want silence", res)
	}
	if data, err := os.ReadFile(log); err != nil || !strings.Contains(string(data), `"skipped"`) {
		t.Errorf("log = %q, %v, want the skipped file", data, err)
	}
	put(t, filepath.Join(root, configName), "repo = \"r\"\nref = \"v0.15.0\"\nstacks = [\"go\"]\n")
	if res := run(t, detectRulesRef, p); !res.Missing {
		t.Errorf("detectRulesRef = %+v, want the old pin", res)
	}
}

// Of several roots inside the range one is named: one that needs something before one whose branch
// waits, and the next one after a decline.
func TestRulesRefreshOfSeveralRoots(t *testing.T) {
	top, p := refreshProject(t, "v0.16.0", autoOn)
	svc := filepath.Join(top, "svc")
	commitFile(t, top, "svc/"+configName, "repo = \"r\"\nref = \"v0.16.0\"\nstacks = [\"go\"]\n")
	p.StackRoots = map[string]string{"go": svc}
	p.ItemID = "core.rules_refresh"
	if res := run(t, detectRulesRefresh, p); res.Root != top {
		t.Errorf("detectRulesRefresh = %+v, want the Git root", res)
	}
	refreshtest.CommitBranch(t, top, "buenzli/refresh-v0.17.0")
	if res := run(t, detectRulesRefresh, p); res.Root != svc || !strings.HasPrefix(res.Vars["fix"], "Ask ") {
		t.Errorf("detectRulesRefresh with the branch of the Git root = %+v, want the offer for %s", res, svc)
	}
	p.Declined = declineOnly(svc)
	if res := run(t, detectRulesRefresh, p); res.Root != top || !strings.Contains(res.Vars["fix"], "waits for your merge") {
		t.Errorf("detectRulesRefresh after the decline of %s = %+v, want the waiting branch of the Git root", svc, res)
	}
}

// auto also holds for a pin below the supported range: the refresh runs unasked, the merge does
// not.
func TestAutoBelowTheRange(t *testing.T) {
	root, p := refreshProject(t, "v0.3.1", autoOn)
	got, ok := p.Refresh(t.Context(), root, "v0.3.1")
	for _, want := range []string{"[refresh] auto is set: without asking first, run ", "the merge is the user's decision", "Tell the user that it ran."} {
		if !ok || !strings.Contains(got.Fix, want) {
			t.Errorf("Refresh = %+v, %v, want the fix to hold %q", got, ok, want)
		}
	}
}

func TestNoRefreshOfferForAnInvalidConfig(t *testing.T) {
	for name, extra := range map[string]string{
		"an invalid auto":  "[refresh]\nauto = \"yes\"\n",
		"an unknown table": autoOn + "[unknown]\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, p := refreshProject(t, "v0.16.0", extra)
			if got := run(t, detectRulesRefresh, p); got.Missing {
				t.Errorf("detectRulesRefresh = %+v, want silence", got)
			}
		})
	}
}

func TestDeclineWinsOverAuto(t *testing.T) {
	root, _ := refreshProject(t, "v0.16.0", autoOn)
	o := Options{binary: "0.17.0"}
	opts := items(it("core.rules_refresh", "core.rules_refresh", map[string]any{"message": "{problem}", "fix": "{fix}", "options": map[string]any{"vars": []any{"problem", "fix"}}}))
	data := t.TempDir()
	got := text(t, handled(t)(o.handle(t.Context(), event(root), env(opts, data))))
	if !strings.Contains(got, "[refresh] auto is set") {
		t.Errorf("setup check = %q, want the auto text", got)
	}
	if _, err := Decline(data, "core.rules_refresh", root, ""); err != nil {
		t.Fatal(err)
	}
	if d := handled(t)(o.handle(t.Context(), event(root), env(opts, data))); len(d.Context) != 0 {
		t.Errorf("setup check after the decline = %q, want nothing", d.Context)
	}
}

// A no to the offer holds for the minor version it was for: silent for its patches, asked again for
// the next one when the project has moved by hand meanwhile. The printed command records it, in
// both stores.
func TestRefreshDeclineHoldsForTheMinor(t *testing.T) {
	for _, store := range []string{"data folder", "project file"} {
		t.Run(store, func(t *testing.T) {
			root, _ := refreshProject(t, "v0.16.0", "")
			opts := items(it("core.rules_refresh", "core.rules_refresh", map[string]any{"message": "{problem}", "fix": "{fix}", "options": map[string]any{"vars": []any{"problem", "fix"}}}))
			data := ""
			if store == "data folder" {
				data = t.TempDir()
			}
			asks := func(binary, pin string) bool {
				t.Helper()
				put(t, filepath.Join(root, configName), "repo = \"r\"\nref = \""+pin+"\"\nstacks = [\"go\"]\n")
				refreshtest.Git(t, root, "commit", "-q", "--allow-empty", "-m", "pin", "--", configName)
				d := handled(t)(Options{binary: binary}.handle(t.Context(), event(root), env(opts, data)))
				if len(d.Context) == 0 {
					return false
				}
				minor := binary[:strings.LastIndex(binary, ".")]
				for _, want := range []string{"a no holds for v" + minor + ".", "--root " + quotedRoot(root) + " --for v" + minor + " --"} {
					if !strings.Contains(d.Context[0], want) {
						t.Errorf("setup check of %s = %q, want %q", binary, d.Context[0], want)
					}
				}
				return true
			}
			if !asks("0.17.0", "v0.16.0") {
				t.Fatal("no offer before the decline")
			}
			var err error
			if data != "" {
				_, err = Decline(data, "core.rules_refresh", root, "v0.17")
			} else {
				_, err = DeclineFallback(root, "core.rules_refresh", root, "v0.17")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, tt := range []struct {
				binary, pin string
				want        bool
			}{{"0.17.0", "v0.16.0", false}, {"0.17.3", "v0.16.0", false}, {"0.18.0", "v0.17.0", true}} {
				if got := asks(tt.binary, tt.pin); got != tt.want {
					t.Errorf("after a no for v0.17, plugin %s asks about pin %s = %v, want %v", tt.binary, tt.pin, got, tt.want)
				}
			}
		})
	}
}

// A refresh branch of an earlier patch of the plugin's minor silences the question of its root,
// and of no other; with auto the branch must be the one of this version.
func TestQuestionSilentWhileABranchOfTheMinorWaits(t *testing.T) {
	for _, tt := range []struct {
		name, branch, extra string
		want                bool
	}{
		{"an earlier patch", "buenzli/refresh-v0.17.0", "", false},
		{"another minor", "buenzli/refresh-v0.16.3", "", true},
		{"another root", "buenzli/refresh-v0.17.0-svc", "", true},
		{"an earlier patch, auto", "buenzli/refresh-v0.17.0", autoOn, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, "v0.16.0", tt.extra)
			p.binary = "0.17.2"
			refreshtest.Git(t, root, "branch", tt.branch)
			if res := run(t, detectRulesRefresh, p); res.Missing != tt.want {
				t.Errorf("detectRulesRefresh with %s = %+v, want Missing %v", tt.branch, res, tt.want)
			}
		})
	}
}

// Where the lookup finds no repository the command would not either (a Git top known only through
// GIT_DIR and GIT_WORK_TREE): no question, and one log line.
func TestNoQuestionWhenTheBranchLookupFails(t *testing.T) {
	log := logTo(t)
	root, p := refreshProject(t, "v0.16.0", "")
	if err := os.RemoveAll(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	if res := run(t, detectRulesRefresh, p); res.Missing {
		t.Errorf("detectRulesRefresh = %+v, want silence", res)
	}
	if data, err := os.ReadFile(log); err != nil || !strings.Contains(string(data), `"skipped"`) {
		t.Errorf("log = %q, %v, want the skipped lookup", data, err)
	}
}

// Outside the range a branch lookup that fails still offers, and is logged: the command looks again.
func TestRefreshOfferedWhenTheBranchLookupFails(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("BUENZLI_CREDO_LOG", log)
	root, p := refreshProject(t, "v0.3.1", "")
	if err := os.RemoveAll(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	got, ok := p.Refresh(t.Context(), root, "v0.3.1")
	if !ok || got.Waiting || !strings.Contains(got.Fix, "refresh --root {root}") {
		t.Errorf("Refresh = %+v, %v, want the command", got, ok)
	}
	if data, err := os.ReadFile(log); err != nil || !strings.Contains(string(data), `"setup_check"`) {
		t.Errorf("log = %q, %v, want the skipped lookup", data, err)
	}
}

// mergedElsewhere puts the repository at root on a new branch "work", makes the refresh branch name
// with a commit of its own, as the command does, and puts that commit into each of refs.
func mergedElsewhere(t *testing.T, root, name string, refs ...string) {
	t.Helper()
	refreshtest.Git(t, root, "checkout", "-q", "-b", "work")
	commit := refreshtest.CommitBranch(t, root, name)
	for _, ref := range refs {
		refreshtest.Git(t, root, "update-ref", ref, commit)
	}
}

// pinFirstOf is how core.stacks begins for the stack rust where the project pins pin.
func pinFirstOf(pin string) string {
	return "The pinned playbook " + pin + " does not have \"rust\" yet, so the pin moves first. "
}

// youngerStackFix is the fix of core.stacks at root for the stack rust, which only 0.17.0 brings.
func youngerStackFix(t *testing.T, p Probe, root string) string {
	t.Helper()
	p.Stacks, p.StackRoots, p.since = []string{"rust"}, map[string]string{"rust": root}, map[string]string{"rust": "0.17.0"}
	return run(t, detectStacks, p).Vars["fix"]
}

// A refresh branch that is merged into another branch does not wait for a merge: the older branch
// the user is on gets it from there. The item on the pin and core.stacks say the same.
func TestRefreshBranchMergedElsewhere(t *testing.T) {
	const (
		name   = "buenzli/refresh-v0.17.0"
		waits  = "Tell the user: \"the branch " + name + " waits for your merge\"."
		merged = "Tell the user: \"the branch " + name + " is merged into main already; this branch gets it by taking main in\"."
	)
	for _, tt := range []struct {
		name string
		refs []string
		want string
	}{
		{"main", []string{"refs/heads/main"}, merged},
		{"work started from it", []string{"refs/heads/a-wip", "refs/remotes/origin/a-wip"}, waits},
		{"the branch alone", []string{"refs/remotes/origin/" + name}, waits},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, "v0.15.0", "")
			mergedElsewhere(t, root, name, tt.refs...)
			got, ok := p.Refresh(t.Context(), root, "v0.15.0")
			want := tt.want + " Do not run the refresh again."
			if !ok || !got.Waiting || got.Fix != want {
				t.Errorf("Refresh = %+v, %v, want Waiting and the fix %q", got, ok, want)
			}
			if fix := youngerStackFix(t, p, root); !strings.HasPrefix(fix, pinFirstOf("v0.15.0")+want) {
				t.Errorf("detectStacks fix = %q, want %q in it", fix, want)
			}
		})
	}
}

// The branch the user is on holds the commit of the refresh branch and the pin is old all the same, as
// after a reverted merge: nothing waits and no other branch helps, so the old branch goes and the
// refresh runs again. Deleting needs a yes, with auto too.
func TestRefreshBranchMergedHere(t *testing.T) {
	const (
		name = "buenzli/refresh-v0.17.0"
		tell = "Tell the user: \"this branch holds the commit of " + name + " already, but the pin here is "
		ask  = "\". Ask the user one question: delete the branch " + name + ", here and on the remote, and move the rules to v0.17.0? " +
			"On a yes look again where a remote has the branch too: `git fetch <remote>`, then `git log HEAD..<remote>/" + name + "`; if that shows a commit, stop and tell the user. " +
			"Else delete the branch with `git branch -d " + name + "` (never -D), then on the remote, and run {buenzli} refresh --root {root}"
	)
	for _, tt := range []struct {
		name, pin, extra string
		detect           Detector
		silent           bool // the item on the pin
	}{
		{"below the range", "v0.15.0", "", detectRulesRef, false},
		{"below the range, auto", "v0.15.0", autoOn, detectRulesRef, false},
		{"inside the range, auto", "v0.16.0", autoOn, detectRulesRefresh, false},
		{"inside the range", "v0.16.0", "", detectRulesRefresh, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, tt.extra)
			refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, name))
			want := tell + tt.pin + ask
			fix := run(t, tt.detect, p).Vars["fix"]
			if tt.silent != (fix == "") || !tt.silent && !strings.HasPrefix(fix, want+": it moves the pin to v0.17.0 ") {
				t.Errorf("fix = %q, want it to start with %q, or none: %v", fix, want, tt.silent)
			}
			if stacks := youngerStackFix(t, p, root); !strings.HasPrefix(stacks, pinFirstOf(tt.pin)+want) {
				t.Errorf("detectStacks fix = %q, want %q in it", stacks, want)
			}
		})
	}
}

// A commit that only the remote's branch has is not lost by an advice to delete it: the branch waits.
func TestRefreshBranchMergedHereButForACommitOfTheRemote(t *testing.T) {
	const name = "buenzli/refresh-v0.17.0"
	root, p := refreshProject(t, "v0.15.0", "")
	refreshtest.Git(t, root, "config", "remote.origin.url", "../elsewhere")
	refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, name))
	refreshtest.CommitOn(t, root, name, "refs/remotes/origin/"+name)
	got, ok := p.Refresh(t.Context(), root, "v0.15.0")
	if want := "Tell the user: \"the branch " + name + " waits for your merge\". Do not run the refresh again."; !ok || got.Fix != want {
		t.Errorf("Refresh = %+v, %v, want the fix %q", got, ok, want)
	}
}

// The command starts from HEAD: where an uncommitted change of the pin parts HEAD from the working tree,
// it would move another pin, or none, so it is not named as the fix. Another change of the file is no
// matter.
func TestRefreshOfAnUncommittedPin(t *testing.T) {
	const (
		name = "buenzli/refresh-v0.17.0"
		wait = " Do not run the refresh before they commit or undo that change: it starts from HEAD."
	)
	told := func(head string) string {
		return "Tell the user: \"the pin v0.16.0 is an uncommitted change of buenzli.toml, HEAD holds " + head + "\"." + wait
	}
	for _, tt := range []struct {
		name, head, extra string // the pin and the end of the committed file; "" for no file in HEAD
		here              bool   // HEAD holds the commit of the refresh branch
		want              string // the whole fix; "" for one that names the command
	}{
		{"HEAD is at the target", "v0.17.0", autoOn, false, told("v0.17.0")},
		{"HEAD is at the target after the merge", "v0.17.0", autoOn, true, told("v0.17.0")},
		{"HEAD is older", "v0.15.0", autoOn, false, told("v0.15.0")},
		{"HEAD holds a branch name", "main {x}", autoOn, false, told("another one")},
		{"the same pin", "0.16.0", autoOn, false, ""},
		{"another line of the file", "v0.16.0", "# mine\n" + autoOn, false, ""},
		{"no file in HEAD", "", "", false, "Tell the user: \"the pin v0.16.0 in buenzli.toml is not committed yet\"." + wait},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, cmp.Or(tt.head, "v0.16.0"), tt.extra)
			if tt.head == "" {
				refreshtest.Git(t, root, "rm", "-q", "--cached", configName)
				refreshtest.Git(t, root, "commit", "-q", "-m", "no pin")
			}
			if tt.here {
				refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, name))
			}
			put(t, filepath.Join(root, configName), "repo = \"r\"\nref = \"v0.16.0\"\nstacks = [\"go\"]\n"+autoOn)
			fix := run(t, detectRulesRefresh, p).Vars["fix"]
			if tt.want == "" && !strings.Contains(fix, "{buenzli} refresh --root {root}") || tt.want != "" && fix != tt.want {
				t.Errorf("fix = %q, want %q, or the command for \"\"", fix, tt.want)
			}
			if stacks := youngerStackFix(t, p, root); !strings.HasPrefix(stacks, pinFirstOf("v0.16.0")+tt.want) {
				t.Errorf("detectStacks fix = %q, want %q in it", stacks, tt.want)
			}
		})
	}
}

// A look into HEAD that fails is logged. It keeps the command for a pin that no longer works, since the
// command looks again; one inside the range is not worth a question then.
func TestRefreshWhenHeadCannotBeRead(t *testing.T) {
	for _, tt := range []struct {
		pin    string
		detect Detector
		want   bool
	}{{"v0.16.0", detectRulesRefresh, false}, {"v0.15.0", detectRulesRef, true}} {
		t.Run(tt.pin, func(t *testing.T) {
			log := logTo(t)
			_, p := refreshProject(t, tt.pin, "")
			fakegit.Install(t, fakegit.Rule{Sub: "ls-tree", Exit: 3})
			res := run(t, tt.detect, p)
			if got := strings.Contains(res.Vars["fix"], "Run {buenzli} refresh --root {root}"); res.Missing != tt.want || got != tt.want {
				t.Errorf("result = %+v, want the command: %v", res, tt.want)
			}
			if data := readLog(t, log); !strings.Contains(data, `"skipped"`) {
				t.Errorf("log = %q, want the skipped look-up", data)
			}
		})
	}
}

// A look-up of the merge that fails keeps the text for a branch that waits, and is logged.
func TestWaitingBranchWhenTheMergeLookupFails(t *testing.T) {
	const name = "buenzli/refresh-v0.17.0"
	for _, sub := range []string{"--contains", "rev-list"} {
		t.Run(sub, func(t *testing.T) {
			log := logTo(t)
			root, p := refreshProject(t, "v0.15.0", "")
			mergedElsewhere(t, root, name, "refs/heads/main")
			fakegit.Install(t, fakegit.Rule{Sub: sub, Exit: 3})
			got, ok := p.Refresh(t.Context(), root, "v0.15.0")
			if want := "Tell the user: \"the branch " + name + " waits for your merge\". Do not run the refresh again."; !ok || got.Fix != want {
				t.Errorf("Refresh = %+v, %v, want the fix %q", got, ok, want)
			}
			if data := readLog(t, log); !strings.Contains(data, `"skipped"`) {
				t.Errorf("log = %q, want the skipped look-up", data)
			}
		})
	}
}

// The branch of a root below the Git top is named for the folder as Git names it, whatever links
// lead there.
func TestRefreshBranchOfALinkedRoot(t *testing.T) {
	top, p := refreshProject(t, "v0.17.0", "")
	commitFile(t, top, "svc/"+configName, "repo = \"r\"\nref = \"v0.3.1\"\nstacks = [\"go\"]\n")
	refreshtest.CommitBranch(t, top, "buenzli/refresh-v0.17.0-svc")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(top, "svc"), link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if got, ok := p.Refresh(t.Context(), link, "v0.3.1"); !ok || !got.Waiting {
		t.Errorf("Refresh of the link = %+v, %v, want the waiting branch", got, ok)
	}
}

// The entry of a stack and the move of the pin change the same files, so the item on the stack says
// which comes first.
func TestStacksEntryBesideAnOldPin(t *testing.T) {
	const item = " If an item on this pin is in this session too, ask for that one first; on a yes this edit comes after the merge of its branch."
	there := func(patch string) string {
		return " The branch buenzli/refresh-v0.17." + patch + " is there and changes the same files: if the user wants it, merge it before this edit."
	}
	for _, tt := range []struct{ name, pin, branch, binary, want string }{
		{"offered", "v0.16.0", "", "0.17.0", item},
		{"out of the range", "v0.15.0", "", "0.17.0", item},
		{"the branch waits, silently inside the range", "v0.16.0", "0", "0.17.0", there("0")},
		{"the branch of an earlier patch", "v0.16.0", "0", "0.17.1", there("0")},
		{"at the version of the plugin", "v0.17.0", "", "0.17.0", "propose the commit."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, "")
			if tt.branch != "" {
				refreshtest.CommitBranch(t, root, "buenzli/refresh-v0.17."+tt.branch)
			}
			p.binary = tt.binary
			p.Stacks, p.StackRoots, p.since = []string{"rust"}, map[string]string{"rust": root}, map[string]string{"rust": "0.8.0"}
			if fix := run(t, detectStacks, p).Vars["fix"]; !strings.HasPrefix(fix, "Ask the user; on a yes edit") || !strings.HasSuffix(fix, tt.want) {
				t.Errorf("fix = %q, want the edit and %q", fix, tt.want)
			}
		})
	}
}

// A branch of an earlier patch brings the stack too, so no second one is made beside it.
func TestYoungerStackWithABranchOfAnEarlierPatch(t *testing.T) {
	const name = "buenzli/refresh-v0.17.0"
	root, p := refreshProject(t, "v0.15.0", "")
	refreshtest.CommitBranch(t, root, name)
	p.binary = "0.17.1"
	if fix := youngerStackFix(t, p, root); !strings.Contains(fix, "the branch "+name+" is there already") || strings.Contains(fix, "{buenzli} refresh") {
		t.Errorf("fix = %q, want the branch %s and no command", fix, name)
	}
}

// The hint about a long run stays where HEAD cannot be read.
func TestSlowRefreshWhenHeadCannotBeRead(t *testing.T) {
	logTo(t)
	root := refreshtest.Fixture(t)
	put(t, filepath.Join(root, configName), "stacks = [\"elixir\"]\notp_app = \"demo\"\n")
	put(t, filepath.Join(root, "pin.txt"), "v0.15.0")
	p := probe(root, nil)
	p.binary = "0.17.0"
	p.pinners = map[string]Pinner{"elixir": fakePinner{}}
	fakegit.Install(t, fakegit.Rule{Sub: "rev-parse", Exit: 3})
	if got, ok := p.Refresh(t.Context(), root, "v0.15.0"); !ok || !strings.Contains(got.Fix, "20 minutes") {
		t.Errorf("Refresh = %q, %v, want the command with the hint", got.Fix, ok)
	}
}

// main pins the release already and the refresh branch is deleted, as after a merge: a feature branch
// from before gets the refresh by taking main in, so it is not offered again, with auto neither.
func TestRefreshThatMainHasAlready(t *testing.T) {
	for _, extra := range []string{"", autoOn} {
		root, p := refreshProject(t, "v0.16.0", extra)
		refreshtest.Git(t, root, "branch", "-M", "main")
		refreshtest.Git(t, root, "branch", "work")
		commitFile(t, root, configName, "repo = \"https://example.invalid/r.git\"\nref = \"v0.17.0\"\nstacks = [\"go\"]\n"+extra)
		refreshtest.Git(t, root, "checkout", "-q", "work")
		got, ok := p.Refresh(t.Context(), root, "v0.16.0")
		if extra == "" && ok {
			t.Errorf("Refresh = %+v, want no question", got)
		}
		if want := "Tell the user: \"main pins v0.17.0 or newer already; this branch gets it by taking main in\". Do not run the refresh again."; extra != "" && got.Fix != want {
			t.Errorf("Refresh with auto = %+v, %v, want the fix %q", got, ok, want)
		}
	}
}

// Where main has the refresh already, the edit of `stacks` changes the file that main changes too.
func TestStacksEntryWhenMainHasTheRefresh(t *testing.T) {
	root, p := refreshProject(t, "v0.16.0", "")
	refreshtest.Git(t, root, "branch", "-M", "main")
	refreshtest.Git(t, root, "branch", "work")
	commitFile(t, root, configName, "repo = \"https://example.invalid/r.git\"\nref = \"v0.17.0\"\nstacks = [\"go\"]\n")
	refreshtest.Git(t, root, "checkout", "-q", "work")
	if plan, ok := p.Refresh(t.Context(), root, "v0.16.0"); ok {
		t.Errorf("Refresh = %+v inside the range, want silence", plan)
	}
	p.Stacks, p.StackRoots = []string{"rust"}, map[string]string{"rust": root}
	if fix := run(t, detectStacks, p).Vars["fix"]; !strings.Contains(fix, "take main in before this edit") {
		t.Errorf("fix = %q, want main first", fix)
	}
}
