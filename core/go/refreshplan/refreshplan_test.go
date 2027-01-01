package refreshplan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
	"github.com/Che4ter/agent-buenzli/core/go/refreshbranch"
)

const (
	to     = "v0.8.0"
	branch = "buenzli/refresh-v0.8.0"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, root string, names ...string) {
	t.Helper()
	refreshtest.Git(t, root, append([]string{"add", "-A", "-f", "--"}, names...)...)
	refreshtest.Git(t, root, append([]string{"commit", "-q", "-m", "x", "--"}, names...)...)
}

// ref is a buenzli.toml with the pin v.
func ref(v string) string { return "repo = \"r\"\nref = \"" + v + "\"\nstacks = [\"go\"]\n" }

// textSource is a stack that pins in pin.txt, with the lock file lock.txt; a file beside.txt keeps it
// from reading the pin.
type textSource struct{}

func (textSource) Pin(ctx context.Context, files Files, _ string) (Pin, bool, error) {
	data, found, err := files.Read(ctx, "pin.txt", 100)
	if err != nil || !found {
		return Pin{}, false, err
	}
	lock, _, err := files.Read(ctx, "lock.txt", 100)
	pin := Pin{File: "pin.txt", Version: string(data), Lock: Lock{File: "lock.txt", Version: string(lock), Finish: []string{"finish"}}}
	_, beside, berr := files.Read(ctx, "beside.txt", 100)
	if berr != nil {
		return Pin{}, false, berr
	}
	if pin.Version == "odd" || beside {
		pin.Version, pin.Refused = "", &Refused{Reason: "odd", Steps: []string{"by hand"}}
	}
	return pin, true, err
}

// here is a branch that HEAD holds, waits one that it does not.
func here(t *testing.T, root string) {
	t.Helper()
	refreshtest.Git(t, root, "update-ref", "HEAD", refreshtest.CommitBranch(t, root, branch))
}

func waits(t *testing.T, root string) {
	t.Helper()
	refreshtest.CommitBranch(t, root, branch)
}

func TestMake(t *testing.T) {
	const config, own = "buenzli.toml", "pin.txt"
	type files map[string]string
	old := files{config: ref("v0.7.0")}
	for _, tt := range []struct {
		name string
		head files // committed
		tree files // then changed in the working tree; "" removes
		git  func(t *testing.T, root string)
		want Plan // without To, Branch, Pin and By
		pin  string
	}{
		{name: "at the target", head: files{config: ref("0.8.0")}, git: waits, want: Plan{State: Current}, pin: "0.8.0"},
		{name: "newer", head: files{config: ref("v0.8.1")}, want: Plan{State: Newer}, pin: "v0.8.1"},
		{name: "older", head: old, want: Plan{State: Ready}, pin: "v0.7.0"},
		{name: "older, of a stack", head: files{own: "v0.7.0", "lock.txt": "v0.7.0"}, want: Plan{State: Ready}, pin: "v0.7.0"},
		{name: "another line changed", head: old, tree: files{config: ref("0.7.0") + "# mine\n"}, want: Plan{State: Ready}, pin: "v0.7.0"},
		{name: "written in another form, not committed", head: old, tree: files{config: ref(`""v0.7.0""`)}, want: Plan{State: Ready}, pin: "v0.7.0"},
		{name: "a branch of an earlier patch", head: old, git: func(t *testing.T, root string) {
			refreshtest.Git(t, root, "branch", "buenzli/refresh-v0.8.9")
		}, want: Plan{State: Ready, Earlier: "buenzli/refresh-v0.8.9"}, pin: "v0.7.0"},
		{name: "the branch waits", head: old, git: waits, want: Plan{State: Waiting}, pin: "v0.7.0"},
		{name: "the branch waits, by hand", head: files{config: ref("main")}, git: waits, want: Plan{State: Waiting}, pin: "main"},
		{name: "the branch waits, and the pin is changed", head: old, tree: files{config: ref("v0.7.1")}, git: waits, want: Plan{State: Waiting}, pin: "v0.7.0"},
		{name: "merged elsewhere", head: old, git: func(t *testing.T, root string) {
			refreshtest.Git(t, root, "checkout", "-q", "-b", "work")
			refreshtest.Git(t, root, "update-ref", "refs/heads/main", refreshtest.CommitBranch(t, root, branch))
		}, want: Plan{State: Waiting, Into: "main"}, pin: "v0.7.0"},
		{name: "merged here", head: old, git: here, want: Plan{State: LeftOver}, pin: "v0.7.0"},
		{name: "another ref in the way", head: old, git: func(t *testing.T, root string) { refreshtest.Git(t, root, "branch", "buenzli") },
			want: Plan{State: Blocked, Obstacle: refreshbranch.Obstacle{Ref: "refs/heads/buenzli"}}, pin: "v0.7.0"},
		{name: "no pin", want: Plan{State: ByHand, Refused: noPin}},
		{name: "a pin that is not in HEAD", tree: old, want: Plan{State: Uncommitted, Change: Change{File: config, Here: "v0.7.0"}}},
		{name: "a changed pin", head: files{config: ref("v0.6.0")}, tree: old,
			want: Plan{State: Uncommitted, Change: Change{File: config, Here: "v0.7.0", Head: "v0.6.0"}}, pin: "v0.6.0"},
		{name: "HEAD is at the target", head: files{config: ref("v0.8.0")}, tree: old, git: here,
			want: Plan{State: Uncommitted, Change: Change{File: config, Here: "v0.7.0", Head: "v0.8.0"}}, pin: "v0.8.0"},
		{name: "HEAD holds a branch name", head: files{config: ref("main")}, tree: old,
			want: Plan{State: Uncommitted, Change: Change{File: config, Here: "v0.7.0", Head: "main"}}, pin: "main"},
		{name: "HEAD holds a config that is refused", head: files{config: "ref = 1\n"}, tree: old,
			want: Plan{State: Uncommitted, Change: Change{File: config, Here: "v0.7.0"}}},
		{name: "a changed lock", head: files{own: "v0.7.0", "lock.txt": "v0.7.0"}, tree: files{"lock.txt": "v0.7.1"},
			want: Plan{State: Uncommitted, Change: Change{File: "lock.txt", Here: "v0.7.1", Head: "v0.7.0"}}, pin: "v0.7.0"},
		{name: "a stack's file changed to one that cannot be read", head: files{own: "v0.7.0"}, tree: files{own: "odd"},
			want: Plan{State: Uncommitted, Change: Change{File: own, Head: "v0.7.0"}}, pin: "v0.7.0"},
		{name: "the lock is behind", head: files{own: "v0.8.0", "lock.txt": "v0.7.0"},
			want: Plan{State: LockBehind, Refused: &Refused{Reason: "pin.txt pins v0.8.0 already, lock.txt does not", Steps: []string{"finish"}}}, pin: "v0.8.0"},
		{name: "the lock is behind a change", head: files{own: "v0.7.0", "lock.txt": "v0.7.0"}, tree: files{own: "v0.8.1"},
			want: Plan{State: LockBehind, Refused: &Refused{Reason: "pin.txt pins v0.8.1 already, lock.txt does not", Steps: []string{"finish"}}}, pin: "v0.8.1"},
		{name: "a commit id", head: files{config: ref("0123abc")}, git: here,
			want: Plan{State: ByHand, Refused: &Refused{Reason: "buenzli.toml pins the commit or branch \"0123abc\", not a release", Steps: RefSteps(to)}}, pin: "0123abc"},
		{name: "a stack's refusal", head: files{own: "odd"}, want: Plan{State: ByHand, Refused: &Refused{Reason: "odd", Steps: []string{"by hand"}}}},
		{name: "a changed pin that no file but another one hides", head: files{own: "v0.7.0"}, tree: files{"beside.txt": "x"}, want: Plan{State: Ready}, pin: "v0.7.0"},
		{name: "HEAD holds a config that is refused, the pin is elsewhere", head: files{config: "ref = 1\n", own: "v0.7.0"}, tree: files{config: "stacks = [\"elixir\"]\notp_app = \"demo\"\n"},
			want: Plan{State: Uncommitted, Change: Change{File: config}}},
		{name: "the lock is behind, and the branch waits", head: files{own: "v0.8.0", "lock.txt": "v0.7.0"}, git: waits, want: Plan{State: Waiting}, pin: "v0.8.0"},
		{name: "one pin and one place that cannot be read", head: files{config: ref("v0.7.0"), own: "odd"},
			want: Plan{State: ByHand, Refused: &Refused{Reason: "odd", Steps: []string{"by hand"}}}},
		{name: "two pins", head: files{config: ref("v0.7.0"), own: "v0.6.0"}, want: Plan{State: ByHand, Twice: true, Refused: &Refused{
			Reason: "HEAD pins agent-buenzli twice in this folder (\"v0.7.0\" and \"v0.6.0\")",
			Steps:  []string{"move both pins to v0.8.0 and write the rules by hand, as the upgrading section of its CHANGELOG says"},
		}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := refreshtest.FixtureWith(t, tt.head)
			for name, text := range tt.tree {
				put(t, filepath.Join(root, name), text)
			}
			if tt.git != nil {
				tt.git(t, root)
			}
			got := Make(t.Context(), Request{Top: root, To: to, WorkTree: root, Sources: map[string]Source{"text": textSource{}}})
			tt.want.To, tt.want.Branch = to, branch
			if diff := cmp.Diff(tt.want, got, cmpopts.IgnoreFields(Plan{}, "Pin", "By")); diff != "" || got.Pin.Version != tt.pin {
				t.Errorf("Make: pin %q, want %q; plan (-want +got):\n%s", got.Pin.Version, tt.pin, diff)
			}
		})
	}
}

// Without the working tree the plan is that of the commit, whatever the user changed since.
func TestMakeOfTheCommitAlone(t *testing.T) {
	root := refreshtest.Fixture(t)
	put(t, filepath.Join(root, "svc", "buenzli.toml"), ref("v0.7.0"))
	commit(t, root, "svc")
	put(t, filepath.Join(root, "svc", "buenzli.toml"), ref("v0.6.0"))
	got := Make(t.Context(), Request{Top: root, Rel: "svc", To: to})
	if got.State != Ready || got.Err != nil || got.Pin.Version != "v0.7.0" || got.Branch != branch+"-svc" {
		t.Errorf("Make = %+v, want Ready from the committed v0.7.0", got)
	}
}

// A repository without a commit holds no pin; that is no failure.
func TestMakeWithoutACommit(t *testing.T) {
	refreshtest.Fixture(t) // the isolated Git config
	root := t.TempDir()
	refreshtest.Git(t, root, "init", "-q")
	put(t, filepath.Join(root, "buenzli.toml"), ref("v0.7.0"))
	got := Make(t.Context(), Request{Top: root, To: to, WorkTree: root})
	if want := (Change{File: "buenzli.toml", Here: "v0.7.0"}); got.State != Uncommitted || got.Change != want || got.Err != nil {
		t.Errorf("Make = %+v, want Uncommitted with %+v", got, want)
	}
}

// A branch without a commit in a repository that has others is no failure either.
func TestMakeOnAnOrphanBranch(t *testing.T) {
	root := refreshtest.Fixture(t)
	refreshtest.Git(t, root, "checkout", "-q", "--orphan", "fresh")
	put(t, filepath.Join(root, "buenzli.toml"), ref("v0.7.0"))
	got := Make(t.Context(), Request{Top: root, To: to, WorkTree: root})
	if got.State != Uncommitted || got.Err != nil {
		t.Errorf("Make = %+v, want Uncommitted without an error", got)
	}
}

// Where HEAD cannot be read, the plan still says what the pin of the working tree is like.
func TestMakeKeepsThePinOfTheWorkTree(t *testing.T) {
	root := refreshtest.Fixture(t)
	put(t, filepath.Join(root, "pin.txt"), "v0.7.0")
	fakegit.Install(t, fakegit.Rule{Sub: "rev-parse", Exit: 3})
	got := Make(t.Context(), Request{Top: root, To: to, WorkTree: root, Sources: map[string]Source{"text": textSource{}}})
	if got.Err == nil || got.By != "text" || got.Pin.Version != "v0.7.0" {
		t.Errorf("Make = %+v, want an error and the pin of the working tree", got)
	}
}

// In a partial clone Git fetches a missing file when it is read; with Local it does not.
func TestMakeOfAPartialClone(t *testing.T) {
	origin := refreshtest.Fixture(t)
	put(t, filepath.Join(origin, "svc", "buenzli.toml"), ref("v0.7.0"))
	commit(t, origin, "svc")
	refreshtest.Git(t, origin, "config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(t.TempDir(), "clone")
	refreshtest.Git(t, origin, "clone", "-q", "--filter=blob:none", "--sparse", "file://"+filepath.ToSlash(origin), clone)
	missing := func() int {
		t.Helper()
		return strings.Count(refreshtest.Git(t, clone, "rev-list", "--objects", "--missing=print", "HEAD"), "?")
	}
	before := missing()
	if before == 0 {
		t.Fatal("the clone holds every file")
	}
	r := Request{Top: clone, Rel: "svc", To: to, Local: true}
	if got := Make(t.Context(), r); got.Err == nil || missing() != before {
		t.Errorf("Make with Local = %+v, %d files missing, want an error and still %d", got, missing(), before)
	}
	r.Local = false
	if got := Make(t.Context(), r); got.Err != nil || got.State != Ready {
		t.Errorf("Make = %+v, want Ready", got)
	}
}

// The Git calls do not grow with the files: a session start has a deadline.
func TestFetchReadsManyFilesInOneGo(t *testing.T) {
	root := refreshtest.Fixture(t)
	var names []string
	for i := range batch {
		name := fmt.Sprintf("apps/a%d/b.txt", i)
		put(t, filepath.Join(root, filepath.FromSlash(name)), name)
		names = append(names, name, fmt.Sprintf("apps/a%d/none", i))
	}
	commit(t, root, "apps")
	files := Commit(root, "HEAD", "")
	if err := files.Fetch(t.Context(), names, 100); err != nil {
		t.Fatal(err)
	}
	fakegit.Install(t, fakegit.Rule{Sub: "ls-tree", Exit: 3}, fakegit.Rule{Sub: "show", Exit: 3})
	for i, name := range names {
		data, found, err := files.Read(t.Context(), name, 100)
		if want := i%2 == 0; found != want || err != nil || want && string(data) != name {
			t.Errorf("Read(%s) after Fetch = %q, %v, %v, want found %v without another Git call", name, data, found, err, want)
		}
	}
}

// A look-up that fails is in the plan, and the state is what holds without it.
func TestMakeWithAFailingLookup(t *testing.T) {
	for _, tt := range []struct {
		sub, err string
		branch   bool
		want     State
	}{
		{"rev-parse", "find the commit to start from: ", false, Ready},
		{"ls-tree", "read the pin: ", false, Ready},
		{"show", "read the pin: ", false, Ready},
		{"remote", "look for the branch ", false, Ready},
		{"--git-path", "look for refs in the way ", false, Ready},
		{"rev-list", "look for the merge ", true, Waiting},
	} {
		t.Run(tt.sub, func(t *testing.T) {
			root := refreshtest.Fixture(t)
			put(t, filepath.Join(root, "buenzli.toml"), ref("v0.7.0"))
			commit(t, root, "buenzli.toml")
			if tt.branch {
				waits(t, root)
			}
			fakegit.Install(t, fakegit.Rule{Sub: tt.sub, Exit: 3})
			got := Make(t.Context(), Request{Top: root, To: to, WorkTree: root})
			if got.State != tt.want || got.Err == nil || !strings.HasPrefix(got.Err.Error(), tt.err) {
				t.Errorf("Make = state %d, error %v, want %d and %q", got.State, got.Err, tt.want, tt.err)
			}
		})
	}
}

// The same project gives the same answers on disk and in its commit.
func TestFiles(t *testing.T) {
	top := refreshtest.Fixture(t)
	root := filepath.Join(top, "svc")
	put(t, filepath.Join(root, "a.txt"), "a\n")
	put(t, filepath.Join(root, "apps", "one", "b.txt"), "b\n")
	put(t, filepath.Join(root, "apps", "x[1]", "b.txt"), "pattern\n") // Windows takes no "*" in a name
	if err := os.Symlink("apps", filepath.Join(root, "link")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	commit(t, top, "svc")
	for name, files := range map[string]Files{"disk": Dir(root), "commit": Commit(top, "HEAD", "svc")} {
		t.Run(name, func(t *testing.T) {
			for _, tt := range []struct {
				name, text string
				found      bool
				other      *NotFileError
			}{
				{"a.txt", "a\n", true, nil},
				{"apps/one/b.txt", "b\n", true, nil},
				{"apps/x[1]/b.txt", "pattern\n", true, nil},
				{"apps/x1/b.txt", "", false, nil},
				{"none", "", false, nil},
				{"apps/[o]ne/b.txt", "", false, nil}, // no pattern, else it is apps/one
				{"a.txt/none", "", false, nil},
				{"none/none", "", false, nil},
				{"apps", "", false, &NotFileError{Name: "apps"}},
				{"link", "", false, &NotFileError{Name: "link", Link: true}},
				{"link/one/b.txt", "", false, &NotFileError{Name: "link", Link: true}},
			} {
				data, found, err := files.Read(t.Context(), tt.name, 10)
				var other *NotFileError
				errors.As(err, &other)
				if string(data) != tt.text || found != tt.found || !cmp.Equal(other, tt.other) || (err != nil) != (tt.other != nil) {
					t.Errorf("Read(%s) = %q, %v, %v, want %q, %v, %v", tt.name, data, found, err, tt.text, tt.found, tt.other)
				}
			}
			if _, _, err := files.Read(t.Context(), "a.txt", 1); err == nil {
				t.Error("Read of a file over the limit = nil error, want one")
			}
			for _, tt := range []struct {
				dir   string
				names []string
				link  bool
			}{
				{"apps", []string{"one", "x[1]"}, false},
				{"none", nil, false},
				{"a.txt", nil, false},
				{"link", nil, true},
			} {
				names, found, err := files.List(t.Context(), tt.dir)
				if !cmp.Equal(names, tt.names) || found != (tt.names != nil) || (err != nil) != tt.link {
					t.Errorf("List(%s) = %q, %v, %v, want %q", tt.dir, names, found, err, tt.names)
				}
			}
		})
	}
}

// The default branch holds the pin and the refresh branch is gone: taking that branch in is the way,
// except where this branch has it already and moved the pin back.
func TestInDefaultBranch(t *testing.T) {
	root := refreshtest.FixtureWith(t, map[string]string{projconfig.Name: ref("v0.15.0")})
	refreshtest.Git(t, root, "branch", "-M", "main")
	refreshtest.Git(t, root, "branch", "work")
	put(t, filepath.Join(root, projconfig.Name), ref("v0.16.0"))
	commit(t, root, projconfig.Name)
	refreshtest.Git(t, root, "checkout", "-q", "work")
	r := Request{Top: root, To: "v0.16.0", WorkTree: root, Local: true}
	if p := Make(t.Context(), r); p.State != Ready {
		t.Errorf("Make = state %v, want Ready: the command runs here", p.State)
	}
	older := r
	older.To = "v0.15.1" // main is past it
	if p := Make(t.Context(), older).InDefaultBranch(t.Context(), older); p.State != Merged {
		t.Errorf("InDefaultBranch to an older release = state %v, want Merged", p.State)
	}
	put(t, filepath.Join(root, projconfig.Name), ref("v0.15.2"))
	if p := Make(t.Context(), r).InDefaultBranch(t.Context(), r); p.State != Uncommitted {
		t.Errorf("InDefaultBranch = state %v with an uncommitted pin, which Git would not merge over; want Uncommitted", p.State)
	}
	put(t, filepath.Join(root, projconfig.Name), ref("v0.15.0"))
	if p := Make(t.Context(), r).InDefaultBranch(t.Context(), r); p.State != Merged || p.Into != "main" || p.Err != nil {
		t.Errorf("InDefaultBranch = state %v, into %q, %v; want Merged into main", p.State, p.Into, p.Err)
	}
	refreshtest.Git(t, root, "branch", "buenzli") // keeps Git from making the branch, which nobody needs
	if p := Make(t.Context(), r).InDefaultBranch(t.Context(), r); p.State != Merged {
		t.Errorf("InDefaultBranch = state %v with a branch in the way, want Merged", p.State)
	}
	refreshtest.Git(t, root, "branch", "-D", "buenzli")
	refreshtest.Git(t, root, "merge", "-q", "main")
	put(t, filepath.Join(root, projconfig.Name), ref("v0.15.0"))
	commit(t, root, projconfig.Name)
	if p := Make(t.Context(), r).InDefaultBranch(t.Context(), r); p.State != Ready || p.Err != nil {
		t.Errorf("InDefaultBranch = state %v, %v after this branch moved the pin back; want Ready", p.State, p.Err)
	}
}
