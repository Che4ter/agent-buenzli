package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
)

// refreshProject is a Git repository with a go rules config at ref, plus extra, and a probe of a
// final binary 0.11.0 there.
func refreshProject(t *testing.T, ref, extra string) (string, Probe) {
	t.Helper()
	root := refreshtest.Fixture(t)
	put(t, filepath.Join(root, configName), "repo = \"https://example.invalid/r.git\"\nref = \""+ref+"\"\nstacks = [\"go\"]\n"+extra)
	p := probe(root, nil)
	p.binary = "0.11.0"
	return root, p
}

const autoOn = "[refresh]\nauto = true\n"

func TestNoRefreshOfferFromAPreRelease(t *testing.T) {
	root, p := refreshProject(t, "v0.3.1", "")
	for binary, want := range map[string]bool{"0.11.0": true, "0.11.0-rc.1": false, "0.0.0-dev": false, "nightly": false, "": false} {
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
		{"the pin is the binary's", p, root, "v0.11.0", "v0.3.1", false},
		{"a newer pin", p, root, "v0.11.1", "v0.3.1", false},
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
		{name: "an older minor", pin: "v0.10.0", binary: "0.11.0", want: asks},
		{name: "an older minor with a patch", pin: "v0.10.2", binary: "0.11.1", want: asks},
		{name: "auto = false", pin: "v0.10.0", extra: "[refresh]\nauto = false\n", binary: "0.11.0", want: asks},
		{name: "an older patch", pin: "v0.11.0", binary: "0.11.1", want: silent},
		{name: "a pre-release", pin: "v0.10.0-rc.1", binary: "0.11.0", want: silent},
		{name: "the branch is there", pin: "v0.10.0", binary: "0.11.0", branch: true, want: silent},
		{name: "auto, an older minor", pin: "v0.10.0", extra: autoOn, binary: "0.11.0", want: unasked},
		{name: "auto, an older patch", pin: "v0.11.0", extra: autoOn, binary: "0.11.1", want: unasked},
		{name: "auto, a pre-release", pin: "v0.11.0-rc.2", extra: autoOn, binary: "0.11.0", want: silent},
		{name: "auto, the branch is there", pin: "v0.10.0", extra: autoOn, binary: "0.11.0", branch: true, want: waits},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, tt.extra)
			p.binary = tt.binary
			if tt.branch {
				refreshtest.Git(t, root, "branch", "buenzli/refresh-v"+tt.binary)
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
		{"inside the range", "v0.10.0", "", false, refuse("a {b}", nil), byHand, command},
		{"auto", "v0.10.0", autoOn, false, refuse("a {b}", nil), byHand, command},
		{"below the range", "v0.3.1", "", false, refuse("a {b}", nil), byHand, "decline command"},
		{"the branch is there", "v0.10.0", autoOn, true, refuse("a {b}", nil), "waits for your merge", byHand},
		{"no refusal", "v0.10.0", "", false, refuse("", nil), command, byHand},
		{"not known", "v0.10.0", "", false, refuse("", os.ErrPermission), command, byHand},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, tt.pin, tt.extra)
			p.refreshRefusal = tt.refusal
			if tt.branch {
				refreshtest.Git(t, root, "branch", "buenzli/refresh-v0.11.0")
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
	for _, pin := range []string{"v0.9.0", "v0.12.0", "main"} {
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
			main, _ := refreshProject(t, "v0.11.0", "")
			linked := filepath.Join(filepath.Dir(main), "linked")
			put(t, filepath.Join(linked, configName), "repo = \"r\"\nref = \"v0.10.0\"\nstacks = [\"go\"]\n"+extra)
			p := probe(linked, nil)
			p.binary = "0.11.0"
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
	root, p := refreshProject(t, "v0.10.0", "")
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
	put(t, filepath.Join(root, configName), "repo = \"r\"\nref = \"v0.9.0\"\nstacks = [\"go\"]\n")
	if res := run(t, detectRulesRef, p); !res.Missing {
		t.Errorf("detectRulesRef = %+v, want the old pin", res)
	}
}

// Of several roots inside the range one is named: one that needs something before one whose branch
// waits, and the next one after a decline.
func TestRulesRefreshOfSeveralRoots(t *testing.T) {
	top, p := refreshProject(t, "v0.10.0", autoOn)
	svc := filepath.Join(top, "svc")
	put(t, filepath.Join(svc, configName), "repo = \"r\"\nref = \"v0.10.0\"\nstacks = [\"go\"]\n")
	p.StackRoots = map[string]string{"go": svc}
	p.ItemID = "core.rules_refresh"
	if res := run(t, detectRulesRefresh, p); res.Root != top {
		t.Errorf("detectRulesRefresh = %+v, want the Git root", res)
	}
	refreshtest.Git(t, top, "branch", "buenzli/refresh-v0.11.0")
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
			_, p := refreshProject(t, "v0.10.0", extra)
			if got := run(t, detectRulesRefresh, p); got.Missing {
				t.Errorf("detectRulesRefresh = %+v, want silence", got)
			}
		})
	}
}

func TestDeclineWinsOverAuto(t *testing.T) {
	root, _ := refreshProject(t, "v0.10.0", autoOn)
	o := Options{binary: "0.11.0"}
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
			root, _ := refreshProject(t, "v0.10.0", "")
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
			if !asks("0.11.0", "v0.10.0") {
				t.Fatal("no offer before the decline")
			}
			var err error
			if data != "" {
				_, err = Decline(data, "core.rules_refresh", root, "v0.11")
			} else {
				_, err = DeclineFallback(root, "core.rules_refresh", root, "v0.11")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, tt := range []struct {
				binary, pin string
				want        bool
			}{{"0.11.0", "v0.10.0", false}, {"0.11.3", "v0.10.0", false}, {"0.12.0", "v0.11.0", true}} {
				if got := asks(tt.binary, tt.pin); got != tt.want {
					t.Errorf("after a no for v0.11, plugin %s asks about pin %s = %v, want %v", tt.binary, tt.pin, got, tt.want)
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
		{"an earlier patch", "buenzli/refresh-v0.11.0", "", false},
		{"another minor", "buenzli/refresh-v0.10.3", "", true},
		{"another root", "buenzli/refresh-v0.11.0-svc", "", true},
		{"an earlier patch, auto", "buenzli/refresh-v0.11.0", autoOn, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root, p := refreshProject(t, "v0.10.0", tt.extra)
			p.binary = "0.11.2"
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
	root, p := refreshProject(t, "v0.10.0", "")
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

// The branch of a root below the Git top is named for the folder as Git names it, whatever links
// lead there.
func TestRefreshBranchOfALinkedRoot(t *testing.T) {
	top, p := refreshProject(t, "v0.11.0", "")
	put(t, filepath.Join(top, "svc", configName), "repo = \"r\"\nref = \"v0.3.1\"\nstacks = [\"go\"]\n")
	refreshtest.Git(t, top, "branch", "buenzli/refresh-v0.11.0-svc")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(top, "svc"), link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if got, ok := p.Refresh(t.Context(), link, "v0.3.1", "v0.3.1"); !ok || !got.Waiting {
		t.Errorf("Refresh of the link = %+v, %v, want the waiting branch", got, ok)
	}
}
