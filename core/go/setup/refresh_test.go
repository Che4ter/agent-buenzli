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

// refreshProject is a Git repository with a go rules config at ref, plus extra, and a probe of a
// final binary 0.13.0 there.
func refreshProject(t *testing.T, ref, extra string) (string, Probe) {
	t.Helper()
	root := refreshtest.Fixture(t)
	put(t, filepath.Join(root, configName), "repo = \"https://example.invalid/r.git\"\nref = \""+ref+"\"\nstacks = [\"go\"]\n"+extra)
	p := probe(root, nil)
	p.binary = "0.13.0"
	return root, p
}

const autoOn = "[refresh]\nauto = true\n"

func TestNoRefreshOfferFromAPreRelease(t *testing.T) {
	root, p := refreshProject(t, "v0.3.1", "")
	for binary, want := range map[string]bool{"0.13.0": true, "0.13.0-rc.1": false, "0.0.0-dev": false, "nightly": false, "": false} {
		t.Run(binary, func(t *testing.T) {
			p.binary = binary // "" is the test binary's own, a dev build
			if _, got := p.Refresh(t.Context(), root, "v0.3.1", "v0.3.1"); got != want {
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
		name           string
		probe          Probe
		root, pin, ref string
		want           bool
	}{
		{"an old pin", p, root, "v0.3.1", "v0.3.1", true},
		{"no Git", noGit, root, "v0.3.1", "v0.3.1", false},
		{"a root outside the Git top", elsewhere, root, "v0.3.1", "v0.3.1", false},
		{"a ref where the stack pins", p, root, "v0.3.1", "", false},
		{"no config", p, noConfig, "v0.3.1", "", false},
		{"the pin is the binary's", p, root, "v0.13.0", "v0.3.1", false},
		{"a newer pin", p, root, "v0.13.1", "v0.3.1", false},
		{"a pin by commit", p, root, "0123456789abcdef0123456789abcdef01234567", "v0.3.1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, got := tt.probe.Refresh(t.Context(), tt.root, tt.pin, tt.ref); got != tt.want {
				t.Errorf("Refresh(%s, %q, %q) = %v, want %v", tt.root, tt.pin, tt.ref, got, tt.want)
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
		{name: "an older minor", pin: "v0.12.0", binary: "0.13.0", want: asks},
		{name: "an older minor with a patch", pin: "v0.12.2", binary: "0.13.1", want: asks},
		{name: "auto = false", pin: "v0.12.0", extra: "[refresh]\nauto = false\n", binary: "0.13.0", want: asks},
		{name: "an older patch", pin: "v0.13.0", binary: "0.13.1", want: silent},
		{name: "a pre-release", pin: "v0.12.0-rc.1", binary: "0.13.0", want: silent},
		{name: "the branch is there", pin: "v0.12.0", binary: "0.13.0", branch: true, want: silent},
		{name: "auto, an older minor", pin: "v0.12.0", extra: autoOn, binary: "0.13.0", want: unasked},
		{name: "auto, an older patch", pin: "v0.13.0", extra: autoOn, binary: "0.13.1", want: unasked},
		{name: "auto, a pre-release", pin: "v0.13.0-rc.2", extra: autoOn, binary: "0.13.0", want: silent},
		{name: "auto, the branch is there", pin: "v0.12.0", extra: autoOn, binary: "0.13.0", branch: true, want: waits},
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
	refuse := func(reason string, err error) func(string) (string, []string, error) {
		return func(string) (string, []string, error) {
			return reason, []string{"edit {x}", "commit"}, err
		}
	}
	const command = "{buenzli} refresh"
	const byHand = "`buenzli refresh` cannot do it here: a {b}. On a yes, by hand: "
	tests := []struct {
		name, pin, extra string
		branch           bool
		refusal          func(string) (string, []string, error)
		want, not        string
	}{
		{"inside the range", "v0.12.0", "", false, refuse("a {b}", nil), byHand, command},
		{"auto", "v0.12.0", autoOn, false, refuse("a {b}", nil), byHand, command},
		{"below the range", "v0.3.1", "", false, refuse("a {b}", nil), byHand, "decline command"},
		{"the branch is there", "v0.12.0", autoOn, true, refuse("a {b}", nil), "waits for your merge", byHand},
		{"no refusal", "v0.12.0", "", false, refuse("", nil), command, byHand},
		{"not known", "v0.12.0", "", false, refuse("", os.ErrPermission), command, byHand},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, tt.extra)
			p.refreshRefusal = tt.refusal
			if tt.branch {
				refreshtest.CommitBranch(t, root, "buenzli/refresh-v0.13.0")
			}
			got, ok := p.Refresh(t.Context(), root, tt.pin, tt.pin)
			fix := strings.NewReplacer("{{", "{", "}}", "}").Replace(got.Fix)
			if !ok || !strings.Contains(fix, tt.want) || strings.Contains(fix, tt.not) {
				t.Errorf("Refresh = %q, %v; want a fix with %q and without %q", fix, ok, tt.want, tt.not)
			}
		})
	}
}

// Outside the range only core.rules_ref speaks.
func TestRulesRefreshSilentOutsideTheRange(t *testing.T) {
	for _, pin := range []string{"v0.11.0", "v0.14.0", "main"} {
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
			main, _ := refreshProject(t, "v0.13.0", "")
			linked := filepath.Join(filepath.Dir(main), "linked")
			put(t, filepath.Join(linked, configName), "repo = \"r\"\nref = \"v0.12.0\"\nstacks = [\"go\"]\n"+extra)
			p := probe(linked, nil)
			p.binary = "0.13.0"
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
	root, p := refreshProject(t, "v0.12.0", "")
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
	put(t, filepath.Join(root, configName), "repo = \"r\"\nref = \"v0.11.0\"\nstacks = [\"go\"]\n")
	if res := run(t, detectRulesRef, p); !res.Missing {
		t.Errorf("detectRulesRef = %+v, want the old pin", res)
	}
}

// Of several roots inside the range one is named: one that needs something before one whose branch
// waits, and the next one after a decline.
func TestRulesRefreshOfSeveralRoots(t *testing.T) {
	top, p := refreshProject(t, "v0.12.0", autoOn)
	svc := filepath.Join(top, "svc")
	put(t, filepath.Join(svc, configName), "repo = \"r\"\nref = \"v0.12.0\"\nstacks = [\"go\"]\n")
	p.StackRoots = map[string]string{"go": svc}
	p.ItemID = "core.rules_refresh"
	if res := run(t, detectRulesRefresh, p); res.Root != top {
		t.Errorf("detectRulesRefresh = %+v, want the Git root", res)
	}
	refreshtest.CommitBranch(t, top, "buenzli/refresh-v0.13.0")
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
	got, ok := p.Refresh(t.Context(), root, "v0.3.1", "v0.3.1")
	for _, want := range []string{"[refresh] auto is set: without asking first, run ", "merging that branch needs their yes"} {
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
			_, p := refreshProject(t, "v0.12.0", extra)
			if got := run(t, detectRulesRefresh, p); got.Missing {
				t.Errorf("detectRulesRefresh = %+v, want silence", got)
			}
		})
	}
}

func TestDeclineWinsOverAuto(t *testing.T) {
	root, _ := refreshProject(t, "v0.12.0", autoOn)
	o := Options{binary: "0.13.0"}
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
			root, _ := refreshProject(t, "v0.12.0", "")
			opts := items(it("core.rules_refresh", "core.rules_refresh", map[string]any{"message": "{problem}", "fix": "{fix}", "options": map[string]any{"vars": []any{"problem", "fix"}}}))
			data := ""
			if store == "data folder" {
				data = t.TempDir()
			}
			asks := func(binary, pin string) bool {
				t.Helper()
				put(t, filepath.Join(root, configName), "repo = \"r\"\nref = \""+pin+"\"\nstacks = [\"go\"]\n")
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
			if !asks("0.13.0", "v0.12.0") {
				t.Fatal("no offer before the decline")
			}
			var err error
			if data != "" {
				_, err = Decline(data, "core.rules_refresh", root, "v0.13")
			} else {
				_, err = DeclineFallback(root, "core.rules_refresh", root, "v0.13")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, tt := range []struct {
				binary, pin string
				want        bool
			}{{"0.13.0", "v0.12.0", false}, {"0.13.3", "v0.12.0", false}, {"0.14.0", "v0.13.0", true}} {
				if got := asks(tt.binary, tt.pin); got != tt.want {
					t.Errorf("after a no for v0.13, plugin %s asks about pin %s = %v, want %v", tt.binary, tt.pin, got, tt.want)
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
		{"an earlier patch", "buenzli/refresh-v0.13.0", "", false},
		{"another minor", "buenzli/refresh-v0.12.3", "", true},
		{"another root", "buenzli/refresh-v0.13.0-svc", "", true},
		{"an earlier patch, auto", "buenzli/refresh-v0.13.0", autoOn, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, "v0.12.0", tt.extra)
			p.binary = "0.13.2"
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
	root, p := refreshProject(t, "v0.12.0", "")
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
	got, ok := p.Refresh(t.Context(), root, "v0.3.1", "v0.3.1")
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

// A refresh branch that is merged into another branch does not wait for a merge: the older branch
// the user is on gets it from there. The item on the pin and core.stacks say the same.
func TestRefreshBranchMergedElsewhere(t *testing.T) {
	const (
		name   = "buenzli/refresh-v0.13.0"
		waits  = "Tell the user: \"the branch " + name + " waits for your merge\"."
		merged = "Tell the user: \"the branch " + name + " is merged into main already; this branch gets it by taking main in\"."
	)
	for _, tt := range []struct {
		name        string
		refs        []string
		want        string // how both fixes begin
		pin, stacks string // what follows
	}{
		{"main", []string{"refs/heads/main"}, merged,
			" Do not run the refresh again.", " On their yes take main in first; do not run the refresh again and leave `ref` as it is. After that edit "},
		{"work started from it", []string{"refs/heads/a-wip", "refs/remotes/origin/a-wip"}, waits,
			" Do not run the refresh again.", " On their yes merge it first; do not run the refresh again and leave `ref` as it is. After that edit "},
		{"the branch alone", []string{"refs/remotes/origin/" + name}, waits,
			" Do not run the refresh again.", " On their yes merge it first; do not run the refresh again and leave `ref` as it is. After that edit "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, "v0.11.0", "")
			mergedElsewhere(t, root, name, tt.refs...)
			got, ok := p.Refresh(t.Context(), root, "v0.11.0", "v0.11.0")
			if want := tt.want + tt.pin; !ok || !got.Waiting || got.Fix != want {
				t.Errorf("Refresh = %+v, %v, want Waiting and the fix %q", got, ok, want)
			}
			p.Stacks, p.StackRoots = []string{"rust"}, map[string]string{"rust": root}
			if fix, want := run(t, detectStacks, p).Vars["fix"], tt.want+tt.stacks; !strings.HasPrefix(fix, want) {
				t.Errorf("detectStacks fix = %q, want it to start with %q", fix, want)
			}
		})
	}
}

// The branch the user is on holds the commit of the refresh branch and the pin is old all the same, as
// after a reverted merge: nothing waits and no other branch helps, so the old branch goes and the
// refresh runs again. Deleting needs a yes, with auto too.
func TestRefreshBranchMergedHere(t *testing.T) {
	const (
		name = "buenzli/refresh-v0.13.0"
		tell = "Tell the user: \"this branch holds the commit of " + name + " already, but the pin here is "
		ask  = "\". Ask the user one question: delete the branch " + name + ", here and on the remote, and move the rules to v0.13.0? " +
			"On a yes look again where a remote has the branch too: `git fetch <remote>`, then `git log HEAD..<remote>/" + name + "`; if that shows a commit, stop and tell the user. " +
			"Else delete the branch with `git branch -d " + name + "` (never -D), then on the remote, and run {buenzli} refresh --root {root}"
	)
	for _, tt := range []struct {
		name, pin, extra string
		detect           Detector
		silent           bool // the item on the pin
	}{
		{"below the range", "v0.11.0", "", detectRulesRef, false},
		{"below the range, auto", "v0.11.0", autoOn, detectRulesRef, false},
		{"inside the range, auto", "v0.12.0", autoOn, detectRulesRefresh, false},
		{"inside the range", "v0.12.0", "", detectRulesRefresh, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, tt.extra)
			refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, name))
			want := tell + tt.pin + ask
			fix := run(t, tt.detect, p).Vars["fix"]
			if tt.silent != (fix == "") || !tt.silent && !strings.HasPrefix(fix, want+": it moves the pin to v0.13.0 ") {
				t.Errorf("fix = %q, want it to start with %q, or none: %v", fix, want, tt.silent)
			}
			p.Stacks, p.StackRoots = []string{"rust"}, map[string]string{"rust": root}
			stacks := run(t, detectStacks, p).Vars["fix"]
			if tt.silent {
				want = "set `ref` to \"v0.13.0\"" // by hand the old branch is in nobody's way
			}
			if !strings.Contains(stacks, want) || strings.Contains(stacks, "waits for your merge") {
				t.Errorf("detectStacks fix = %q, want %q in it and no branch that waits", stacks, want)
			}
		})
	}
}

// A commit that only the remote's branch has is not lost by an advice to delete it: the branch waits.
func TestRefreshBranchMergedHereButForACommitOfTheRemote(t *testing.T) {
	const name = "buenzli/refresh-v0.13.0"
	root, p := refreshProject(t, "v0.11.0", "")
	refreshtest.Git(t, root, "config", "remote.origin.url", "../elsewhere")
	refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, name))
	refreshtest.CommitOn(t, root, name, "refs/remotes/origin/"+name)
	got, ok := p.Refresh(t.Context(), root, "v0.11.0", "v0.11.0")
	if want := "Tell the user: \"the branch " + name + " waits for your merge\". Do not run the refresh again."; !ok || got.Fix != want {
		t.Errorf("Refresh = %+v, %v, want the fix %q", got, ok, want)
	}
}

// The check reads the pin in the working tree, the command starts from HEAD: where an uncommitted
// change of the pin parts them, the command would move another pin or say that there is nothing to
// do, so it is not named as the fix. Another change of the file is no matter.
func TestRefreshOfAnUncommittedPin(t *testing.T) {
	const (
		name = "buenzli/refresh-v0.13.0"
		wait = " Do not run the refresh before they commit or undo that change: it starts from HEAD."
	)
	told := func(head string) string {
		return "Tell the user: \"the pin v0.12.0 is an uncommitted change of buenzli.toml, HEAD holds " + head + "\"." + wait
	}
	for _, tt := range []struct {
		name, head, extra string // the pin and the end of the committed file; "" for no file in HEAD
		here              bool   // HEAD holds the commit of the refresh branch
		want              string // the whole fix; "" for one that names the command
	}{
		{"HEAD is at the target", "v0.13.0", autoOn, false, told("v0.13.0")},
		{"HEAD is at the target after the merge", "v0.13.0", autoOn, true, told("v0.13.0")},
		{"HEAD is older", "v0.11.0", autoOn, false, told("v0.11.0")},
		{"HEAD holds a branch name", "main {x}", autoOn, false, told("another one")},
		{"the same pin", "0.12.0", autoOn, false, ""},
		{"another line of the file", "v0.12.0", "# mine\n" + autoOn, false, ""},
		{"no file in HEAD: the command says so itself", "", "", false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, cmp.Or(tt.head, "v0.12.0"), tt.extra)
			if tt.head != "" {
				refreshtest.Git(t, root, "add", configName)
				refreshtest.Git(t, root, "commit", "-q", "-m", "pin", "--", configName)
			}
			if tt.here {
				refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, name))
			}
			put(t, filepath.Join(root, configName), "repo = \"r\"\nref = \"v0.12.0\"\nstacks = [\"go\"]\n"+autoOn)
			fix := run(t, detectRulesRefresh, p).Vars["fix"]
			if tt.want == "" && !strings.Contains(fix, "{buenzli} refresh --root {root}") || tt.want != "" && fix != tt.want {
				t.Errorf("fix = %q, want %q, or the command for \"\"", fix, tt.want)
			}
			p.Stacks, p.StackRoots = []string{"rust"}, map[string]string{"rust": root}
			stacks := run(t, detectStacks, p).Vars["fix"]
			if want := tt.want + " The new entry of `stacks` comes after that: start a new session then, and the check says how."; tt.want != "" && stacks != want {
				t.Errorf("detectStacks fix = %q, want %q", stacks, want)
			}
		})
	}
}

// A look into HEAD that fails is logged and keeps the offer: the command looks again.
func TestRefreshWhenHeadCannotBeRead(t *testing.T) {
	log := logTo(t)
	_, p := refreshProject(t, "v0.12.0", "")
	fakegit.Install(t, fakegit.Rule{Sub: "ls-tree", Exit: 3})
	if fix := run(t, detectRulesRefresh, p).Vars["fix"]; !strings.Contains(fix, "{buenzli} refresh --root {root}") {
		t.Errorf("fix = %q, want the command", fix)
	}
	if data := readLog(t, log); !strings.Contains(data, `"skipped"`) {
		t.Errorf("log = %q, want the skipped look-up", data)
	}
}

// What the command refuses is not offered beside an old branch either.
func TestRefusedRefreshWithItsBranchMergedHere(t *testing.T) {
	const name = "buenzli/refresh-v0.13.0"
	root, p := refreshProject(t, "v0.11.0", "")
	p.refreshRefusal = func(string) (string, []string, error) { return "a reason", []string{"edit"}, nil }
	refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, name))
	got, ok := p.Refresh(t.Context(), root, "v0.11.0", "v0.11.0")
	if want := "Ask the user one question: move the rules to v0.13.0? `buenzli refresh` cannot do it here: a reason. On a yes, by hand: edit."; !ok || got.Fix != want {
		t.Errorf("Refresh = %+v, %v, want the fix %q", got, ok, want)
	}
}

// A look-up of the merge that fails keeps the text for a branch that waits, and is logged.
func TestWaitingBranchWhenTheMergeLookupFails(t *testing.T) {
	const name = "buenzli/refresh-v0.13.0"
	for _, sub := range []string{"--contains", "rev-list"} {
		t.Run(sub, func(t *testing.T) {
			log := logTo(t)
			root, p := refreshProject(t, "v0.11.0", "")
			mergedElsewhere(t, root, name, "refs/heads/main")
			fakegit.Install(t, fakegit.Rule{Sub: sub, Exit: 3})
			got, ok := p.Refresh(t.Context(), root, "v0.11.0", "v0.11.0")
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
	top, p := refreshProject(t, "v0.13.0", "")
	put(t, filepath.Join(top, "svc", configName), "repo = \"r\"\nref = \"v0.3.1\"\nstacks = [\"go\"]\n")
	refreshtest.CommitBranch(t, top, "buenzli/refresh-v0.13.0-svc")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(top, "svc"), link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if got, ok := p.Refresh(t.Context(), link, "v0.3.1", "v0.3.1"); !ok || !got.Waiting {
		t.Errorf("Refresh of the link = %+v, %v, want the waiting branch", got, ok)
	}
}
