package refresh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
)

const (
	branch080   = "buenzli/refresh-v0.8.0"
	rulesFolder = ".claude/rules/"
)

// project is a repository with a buenzli.toml, and the playbook it pins.
type project struct {
	top      string // the Git top
	root     string // the folder of buenzli.toml
	playbook string
	repo     string // the playbook as buenzli.toml names it, from root
	temp     string // the temp folder of the refreshes
}

func writeFile(t testing.TB, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// copyPlaybook makes a playbook of the stack android with the tags v0.7.0 and v0.8.0: in v0.8.0 rule a
// has another text, b is gone and c is new.
var copyPlaybook = gitruntest.Copies(func(t testing.TB, repo string) {
	t.Helper()
	rules := filepath.Join(repo, "stacks", "android", "rules")
	refreshtest.Git(t, filepath.Dir(repo), "init", "-q", "-b", "main", repo)
	refreshtest.Git(t, repo, "config", "user.name", "Playbook")
	refreshtest.Git(t, repo, "config", "user.email", "playbook@example.com")
	release := func(tag string) {
		t.Helper()
		refreshtest.Git(t, repo, "add", "-A")
		refreshtest.Git(t, repo, "commit", "-q", "-m", tag)
		refreshtest.Git(t, repo, "tag", tag)
	}
	writeFile(t, filepath.Join(rules, "a.md"), "# A\n\none\n")
	writeFile(t, filepath.Join(rules, "b.md"), "# B\n")
	writeFile(t, filepath.Join(repo, "CHANGELOG.md"), "# Changelog\n\n## v0.7.0\n")
	release("v0.7.0")
	writeFile(t, filepath.Join(rules, "a.md"), "# A\n\ntwo\n")
	writeFile(t, filepath.Join(rules, "c.md"), "# C\n")
	if err := os.Remove(filepath.Join(rules, "b.md")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "CHANGELOG.md"), "# Changelog\n\n## v0.8.0\n\n## v0.7.0\n")
	release("v0.8.0")
})

// config is a buenzli.toml that pins playbook at ref.
func config(playbook, ref string) string {
	return "repo = " + strconv.Quote(playbook) + "\nref = \"" + ref + "\" # the pin\nstacks = [\"android\"]\ncore = false\n"
}

// newProject is a project in the folder rel of the fixture's repository, with the pin v0.7.0 and
// its rules committed.
func newProject(t *testing.T, rel string) project {
	t.Helper()
	t.Setenv("BUENZLI_CHECKOUT", "")
	cache := t.TempDir()
	copyCache(t, cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	var p project
	if rel == "." {
		p = projectAt(topProject(t), rel)
	} else {
		p = projectAt(refreshtest.Fixture(t), rel)
		copyPlaybook(t, p.playbook)
		p.pin(t)
	}
	p.temp = t.TempDir()
	return p
}

// projectAt is the project in the folder rel of the repository top, its playbook beside top.
func projectAt(top, rel string) project {
	return project{top: top, root: filepath.Join(top, filepath.FromSlash(rel)), playbook: filepath.Join(filepath.Dir(top), "playbook"),
		repo: strings.Repeat("../", strings.Count(path.Join("x", rel), "/")+1) + "playbook"}
}

// pin commits the pin v0.7.0 and its rules.
func (p project) pin(t testing.TB) {
	t.Helper()
	p.setConfig(t, config(p.repo, "v0.7.0"))
	p.write(t)
	p.commit(t, projconfig.Name, ".claude")
}

// write writes the rules of the pin.
func (p project) write(t testing.TB) {
	t.Helper()
	if _, err := (fetchrules.Options{}).Write(t.Context(), fetchrules.WriteRequest{Root: p.root, RepoBase: p.root}, io.Discard); err != nil {
		t.Fatal(err)
	}
}

// topProject is the fixture with a project in its top folder and the playbook beside it.
var topProject = refreshtest.FixtureOf(func(t testing.TB, repo string) {
	t.Helper()
	p := projectAt(repo, ".")
	copyPlaybook(t, p.playbook)
	p.pin(t)
})

// copyCache is a cache that holds both releases of copyPlaybook, whose commits are the same in every
// copy: a refresh then checks them and fetches nothing. The tests that change the playbook fetch.
var copyCache = gitruntest.Copies(func(t testing.TB, dir string) {
	t.Helper()
	base := t.TempDir()
	p := projectAt(filepath.Join(base, "repo"), ".")
	copyPlaybook(t, p.playbook)
	t.Setenv("XDG_CACHE_HOME", dir)
	for _, ref := range []string{"v0.7.0", "v0.8.0"} {
		p.setConfig(t, config(p.repo, ref))
		p.write(t)
	}
})

func (p project) setConfig(t testing.TB, text string) {
	t.Helper()
	writeFile(t, filepath.Join(p.root, projconfig.Name), text)
}

// commit commits paths of the project and nothing else.
func (p project) commit(t testing.TB, paths ...string) {
	t.Helper()
	refreshtest.Git(t, p.root, append([]string{"add", "-f", "--"}, paths...)...)
	refreshtest.Git(t, p.root, append([]string{"commit", "-q", "-m", "project", "--"}, paths...)...)
}

// options refresh p to v0.8.0.
func (p project) options() Options { return Options{Version: "0.8.0", TempDir: p.temp} }

// run is one refresh of p. It checks what holds for every outcome: nothing of the user's changed,
// a success adds one ref, anything else none, and no worktree and no temp folder is left.
func (p project) run(t *testing.T, ctx context.Context, o Options) (Result, error) {
	t.Helper()
	check := refreshtest.Watch(t, p.top, p.temp)
	res, err := runRecovered(ctx, o, p.root)
	check(res.Branch)
	if err != nil && !cmp.Equal(res, Result{}) {
		t.Errorf("Run = %+v, %v, want no result with an error", res, err)
	}
	return res, err
}

// runRecovered is o.Run with a panic turned into an error.
func runRecovered(ctx context.Context, o Options, root string) (res Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = Result{}, fmt.Errorf("panic: %v", r)
		}
	}()
	return o.Run(ctx, root, io.Discard)
}

// unchanged compares the user's state with before, but for the branch of res.
func (p project) unchanged(t *testing.T, before map[string]string, res Result) {
	t.Helper()
	refreshtest.Unchanged(t, p.top, before, res.Branch)
}

// branch is the branch the project is on.
func (p project) branch(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(refreshtest.Git(t, p.top, "symbolic-ref", "--short", "HEAD"))
}

// An uncommitted buenzli.toml of a project that pins elsewhere is not in the branch, and it decides
// which rules are written there; a project on no branch says so.
func TestUncommittedConfigOfAnotherPin(t *testing.T) {
	f := &fakeMover{pin: "v0.7.0", move: func(m Move) (Moved, error) {
		writeFile(t, filepath.Join(m.Root, "pin.txt"), m.New)
		return Moved{Paths: []string{"pin.txt"}}, nil
	}}
	p, o := stackProject(t, f)
	p.setConfig(t, "stacks = [\"elixir\"]\ncore = false\n# mine\n")
	refreshtest.Git(t, p.top, "checkout", "-q", "--detach")
	got, err := p.run(t, t.Context(), o)
	if err != nil || got.DirtyConfig != projconfig.Name || got.BaseBranch != "" || got.ByRef {
		t.Errorf("Run = %+v, %v, want DirtyConfig %q, no BaseBranch and not ByRef", got, err, projconfig.Name)
	}
}

// show is the file at path (from the Git top) in the commit ref, "" when it is not there.
func (p project) show(t *testing.T, ref, path string) string {
	t.Helper()
	if refreshtest.Git(t, p.top, "ls-tree", ref, "--", path) == "" {
		return ""
	}
	return refreshtest.Git(t, p.top, "show", ref+":"+path)
}

func wantRefused(t *testing.T, res Result, err error, reason string) {
	t.Helper()
	var r *Refused
	if !errors.As(err, &r) || !strings.Contains(r.Reason, reason) || len(r.Steps) == 0 {
		t.Errorf("Run = %+v, %v, want a *Refused with steps and a reason holding %q", res, err, reason)
	}
}

func TestRunMakesTheBranch(t *testing.T) {
	p := newProject(t, ".")
	head := strings.TrimSpace(refreshtest.Git(t, p.top, "rev-parse", "HEAD"))
	got, err := p.run(t, t.Context(), p.options())
	want := Result{
		Branch: branch080, Base: head, BaseBranch: p.branch(t), ByRef: true, Old: "v0.7.0", New: "v0.8.0",
		Files:     []string{rulesFolder + "android-a.md", rulesFolder + "android-b.md", rulesFolder + "android-c.md", "buenzli.toml"},
		Changelog: []byte("# Changelog\n\n## v0.8.0\n\n## v0.7.0\n"),
	}
	if diff := cmp.Diff(want, got); diff != "" || err != nil {
		t.Fatalf("Run error %v, result (-want +got):\n%s", err, diff)
	}
	if diff := cmp.Diff(config(p.repo, "v0.8.0"), p.show(t, branch080, "buenzli.toml")); diff != "" {
		t.Errorf("buenzli.toml of the branch (-want +got):\n%s", diff)
	}
	if text := p.show(t, branch080, rulesFolder+"android-a.md"); !strings.HasSuffix(text, "# A\n\ntwo\n") {
		t.Errorf("android-a.md of the branch = %q, want the text of v0.8.0", text)
	}
	if text := p.show(t, branch080, rulesFolder+"android-b.md"); text != "" {
		t.Errorf("android-b.md of the branch = %q, want it gone", text)
	}
	const wantLog = "Refresh the agent-buenzli rules from v0.7.0 to v0.8.0\n"
	if log := refreshtest.Git(t, p.top, "log", "--format=%B%P", "-1", branch080); log != wantLog+head+"\n" {
		t.Errorf("commit = %q, want %q on %s", log, wantLog, head)
	}
}

// Each state that does not allow a refresh, and the version a pin is at already.
func TestRefusals(t *testing.T) {
	const commitID = "0123456789abcdef0123456789abcdef01234567"
	pinned := func(ref string) func(*testing.T, *project, *Options) {
		return func(t *testing.T, p *project, _ *Options) {
			p.setConfig(t, config(p.repo, ref))
			p.commit(t, projconfig.Name)
		}
	}
	binary := func(v string) func(*testing.T, *project, *Options) {
		return func(_ *testing.T, _ *project, o *Options) { o.Version = v }
	}
	// linked moves folder to agentrules at the top and commits a link to it in its place.
	linked := func(folder, target string) func(*testing.T, *project, *Options) {
		return func(t *testing.T, p *project, _ *Options) {
			folder := strings.TrimSuffix(folder, "/")
			refreshtest.Git(t, p.top, "mv", folder, "agentrules")
			if err := os.Symlink(target, filepath.Join(p.top, folder)); err != nil {
				t.Skipf("no symlinks: %v", err)
			}
			refreshtest.Git(t, p.top, "config", "core.symlinks", "true")
			refreshtest.Git(t, p.top, "add", folder)
			refreshtest.Git(t, p.top, "commit", "-q", "-m", "link")
		}
	}
	linkSteps := func(folder string) []string {
		return append(refreshplan.RefSteps("v0.8.0")[:2], "commit buenzli.toml and the folder that "+folder+" links to")
	}
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, *project, *Options)
		reason  string
		steps   []string // nil: not compared
	}{
		{"TestPinByCommit", pinned(commitID), "commit or branch \"" + commitID, refreshplan.RefSteps("v0.8.0")},
		{"a pin by branch", pinned("main"), "commit or branch \"main\"", refreshplan.RefSteps("v0.8.0")},
		{"TestPinNewerThanPlugin", pinned("v0.8.1"), "v0.8.1 is newer than this binary (v0.8.0)", nil},
		{"a pre-release binary", binary("0.8.0-rc.1"), "\"0.8.0-rc.1\", not a final release", nil},
		{"a binary without a version", binary("x"), "\"x\", not a final release", nil},
		{"this test binary's own version", binary(""), "\"0.0.0-dev\", not a final release", nil},
		{"TestExistingBranchLocal", func(t *testing.T, p *project, _ *Options) {
			refreshtest.Git(t, p.top, "branch", branch080, "HEAD~1")
		}, "branch " + branch080 + " is there already", nil},
		{"TestExistingBranchRemote", func(t *testing.T, p *project, _ *Options) {
			refreshtest.Git(t, p.top, "remote", "add", "origin", p.playbook)
			refreshtest.Git(t, p.top, "update-ref", "refs/remotes/origin/"+branch080, "HEAD")
		}, "branch " + branch080 + " is there already", nil},
		{"a config that is not committed", func(t *testing.T, p *project, _ *Options) {
			refreshtest.Git(t, p.top, "rm", "-q", "--cached", projconfig.Name)
			refreshtest.Git(t, p.top, "commit", "-q", "-m", "no config")
		}, "HEAD holds no agent-buenzli pin", nil},
		{"TestRootNotInHead", func(t *testing.T, p *project, _ *Options) {
			p.root = filepath.Join(p.top, "new")
			p.setConfig(t, config(p.repo, "v0.7.0"))
		}, "the folder \"new\" is not in HEAD", nil},
		{"a root that is a file in HEAD", func(t *testing.T, p *project, _ *Options) {
			p.root = filepath.Join(p.top, "committed.txt")
			if err := os.Remove(p.root); err != nil {
				t.Fatal(err)
			}
			p.setConfig(t, config(p.repo, "v0.7.0"))
		}, "the folder \"committed.txt\" is not in HEAD", nil},
		{"a config that is a link in HEAD", func(t *testing.T, p *project, _ *Options) {
			writeFile(t, filepath.Join(p.top, "link-text"), filepath.ToSlash(filepath.Join(p.top, projconfig.Name)))
			blob := strings.TrimSpace(refreshtest.Git(t, p.top, "hash-object", "-w", "link-text"))
			refreshtest.Git(t, p.top, "config", "core.symlinks", "true")
			refreshtest.Git(t, p.top, "update-index", "--cacheinfo", "120000,"+blob+","+projconfig.Name)
			refreshtest.Git(t, p.top, "commit", "-q", "-m", "link")
		}, "buenzli.toml is not a regular file in HEAD", refreshplan.RefSteps("v0.8.0")},
		{"a ref that is no line of its own", func(t *testing.T, p *project, _ *Options) {
			p.setConfig(t, strings.Replace(config(p.repo, "v0.7.0"), "ref =", "\"ref\" =", 1))
			p.commit(t, projconfig.Name)
		}, "is not written as one line", refreshplan.RefSteps("v0.8.0")},
		{"two pins", func(_ *testing.T, _ *project, o *Options) {
			o.Movers = map[string]Mover{"other": &fakeMover{pin: "v0.7.0"}}
		}, "pins agent-buenzli twice", nil},
		{"TestIgnoredRulesAreRefused", func(t *testing.T, p *project, _ *Options) {
			writeFile(t, filepath.Join(p.top, ".gitignore"), "ignored.txt\n.claude/\n")
			refreshtest.Git(t, p.top, "rm", "-q", "-r", "--cached", ".claude")
			refreshtest.Git(t, p.top, "add", ".gitignore")
			refreshtest.Git(t, p.top, "commit", "-q", "-m", "ignore")
		}, "Git ignores generated files (\".claude/rules/android-a.md\")",
			[]string{fetchrules.UnignoreAdvice, "commit .gitignore", "run `buenzli refresh` again"}},
		{"a rules folder that is a link in HEAD", linked(rulesFolder, "../agentrules"),
			".claude/rules is a link in HEAD", linkSteps(".claude/rules")},
		{"a folder above the rules that is a link in HEAD", linked(".claude", "agentrules"),
			".claude is a link in HEAD", linkSteps(".claude")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProject(t, ".")
			o := p.options()
			tc.prepare(t, &p, &o)
			res, err := p.run(t, t.Context(), o)
			wantRefused(t, res, err, tc.reason)
			var r *Refused
			if errors.As(err, &r) && tc.steps != nil && !slices.Equal(r.Steps, tc.steps) {
				t.Errorf("steps = %q, want %q", r.Steps, tc.steps)
			}
		})
	}
}

// A ref that keeps Git from making the branch is refused before the mover, which can take minutes,
// is called; the reason names the ref.
func TestRefInTheWayIsRefusedBeforeTheMove(t *testing.T) {
	const again = "run `buenzli refresh` again"
	rename := []string{"rename that branch (`git branch -m <old name> <new name>`), or delete it if nobody needs it", again}
	const pruned = "if the remote has deleted it already, `git fetch --prune <remote>` removes what is left of it here"
	waits := func(project) []string {
		return []string{"read it and merge it, or keep it for later", "to start afresh, delete it, on the remote too, and " + again + "; its commits that are merged nowhere are lost", pruned}
	}
	branch := func(name string) func(*testing.T, project) {
		return func(t *testing.T, p project) { refreshtest.Git(t, p.top, "branch", name) }
	}
	// empty is a ref file without content, as a crash can leave one: Git does not list it.
	empty := func(name string) func(*testing.T, project) {
		return func(t *testing.T, p project) {
			writeFile(t, filepath.Join(p.top, ".git", "refs", "heads", filepath.FromSlash(name)), "")
		}
	}
	remove := func(name string) func(project) []string {
		return func(p project) []string {
			top := strings.TrimSpace(refreshtest.Git(t, p.top, "rev-parse", "--show-toplevel")) // as Git spells it
			file := filepath.Join(top, ".git", "refs", "heads", filepath.FromSlash(name))
			return []string{"delete the file " + file, again}
		}
	}
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, project)
		reason  string
		steps   func(project) []string // nil: rename
	}{
		{"a folder of the name", branch("buenzli"), "refs/heads/buenzli is in the way of the branch " + branch080, nil},
		{"a branch below the name", branch(branch080 + "/x"), "refs/heads/" + branch080 + "/x is in the way of the branch " + branch080, nil},
		{"a packed branch", func(t *testing.T, p project) {
			branch("buenzli")(t, p)
			refreshtest.Git(t, p.top, "pack-refs", "--all")
		}, "refs/heads/buenzli is in the way of the branch " + branch080, nil},
		{"a broken ref of a folder's name", empty("buenzli"),
			"refs/heads/buenzli, a ref that Git cannot read, is in the way of the branch " + branch080, remove("buenzli")},
		{"a broken ref of the name", empty(branch080),
			"refs/heads/" + branch080 + ", a ref that Git cannot read, is in the way of the branch " + branch080, remove(branch080)},
		{"a remote-tracking ref of a branch the remote deleted", func(t *testing.T, p project) {
			refreshtest.Git(t, p.top, "config", "remote.origin.url", "../elsewhere")
			refreshtest.Git(t, p.top, "update-ref", "refs/remotes/origin/"+branch080, refreshtest.CommitBranch(t, p.top, branch080))
			refreshtest.Git(t, p.top, "branch", "-q", "-D", branch080)
		}, "the branch " + branch080 + " is there already", waits},
		{"the branch, merged nowhere", func(t *testing.T, p project) {
			refreshtest.CommitBranch(t, p.top, branch080)
		}, "the branch " + branch080 + " is there already", waits},
		{"the branch, merged elsewhere", func(t *testing.T, p project) {
			refreshtest.Git(t, p.top, "checkout", "-q", "-b", "work")
			refreshtest.Git(t, p.top, "update-ref", "refs/heads/main", refreshtest.CommitBranch(t, p.top, branch080))
		}, "the branch " + branch080 + " is there already, and it is merged into main", func(project) []string {
			return []string{"take main into this branch: that brings the refresh"}
		}},
		{"the branch, and work started from it", func(t *testing.T, p project) {
			refreshtest.CommitBranch(t, p.top, branch080)
			refreshtest.CommitOn(t, p.top, branch080, "refs/heads/wip")
		}, "the branch " + branch080 + " is there already", waits},
		{"the branch, merged here", func(t *testing.T, p project) {
			refreshtest.Git(t, p.top, "update-ref", "HEAD", refreshtest.CommitBranch(t, p.top, branch080))
		}, "the branch " + branch080 + " is there already, and this branch holds its commit, but the pin here is older", func(project) []string {
			return []string{
				"where a remote has the branch too, look again: `git fetch <remote>`, then `git log HEAD..<remote>/" + branch080 + "`; if that shows a commit, stop, since the next step would lose it",
				"delete the branch with `git branch -d " + branch080 + "` (never -D), then on the remote",
				pruned, again,
			}
		}},
		{"the branch, merged here without a commit of the remote", func(t *testing.T, p project) {
			refreshtest.Git(t, p.top, "config", "remote.origin.url", "../elsewhere")
			refreshtest.Git(t, p.top, "update-ref", "HEAD", refreshtest.CommitBranch(t, p.top, branch080))
			refreshtest.CommitOn(t, p.top, branch080, "refs/remotes/origin/"+branch080)
		}, "the branch " + branch080 + " is there already", waits},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeMover{pin: "v0.7.0", move: func(Move) (Moved, error) {
				t.Error("the mover was called")
				return Moved{}, errors.New("called")
			}}
			p, o := stackProject(t, f)
			tc.prepare(t, p)
			_, err := p.run(t, t.Context(), o)
			want := &Refused{Reason: tc.reason, Steps: rename}
			if tc.steps != nil {
				want.Steps = tc.steps(p)
			}
			var got *Refused
			if !errors.As(err, &got) {
				t.Fatalf("Run = %v, want a *Refused", err)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Refused (-want +got):\n%s", diff)
			}
		})
	}
}

// Refs beside the name are in nobody's way.
func TestRefsBesideTheName(t *testing.T) {
	p := newProject(t, ".")
	refreshtest.Git(t, p.top, "config", "remote.origin.url", "../elsewhere")
	for _, ref := range []string{"refs/remotes/origin/buenzli", "refs/tags/buenzli", "refs/heads/buenzli/refresh-v0.7.0", "refs/heads/" + branch080 + "-api"} {
		refreshtest.Git(t, p.top, "update-ref", ref, "HEAD")
	}
	if got, err := p.run(t, t.Context(), p.options()); err != nil || got.Branch != branch080 {
		t.Errorf("Run = %+v, %v, want the branch", got, err)
	}
}

// A branch that is there already, as after a merge, changes nothing: there is nothing to do.
func TestPinIsCurrent(t *testing.T) {
	for _, tc := range []struct{ name, pin, branch string }{
		{"v0.8.0", "v0.8.0", ""},
		{"0.8.0", "0.8.0", ""},
		{"the refresh branch still exists", "v0.8.0", branch080},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProject(t, ".")
			p.setConfig(t, config(p.repo, tc.pin))
			p.commit(t, projconfig.Name)
			if tc.branch != "" {
				refreshtest.Git(t, p.top, "branch", tc.branch)
			}
			got, err := p.run(t, t.Context(), p.options())
			want := Result{Base: strings.TrimSpace(refreshtest.Git(t, p.top, "rev-parse", "HEAD")), BaseBranch: p.branch(t), Old: tc.pin, New: "v0.8.0"}
			if diff := cmp.Diff(want, got); diff != "" || err != nil {
				t.Errorf("Run error %v, result (-want +got):\n%s", err, diff)
			}
		})
	}
}

// Each release is asked for once: the CHANGELOG is read from the commit the rules were written from.
func TestAsksTheNetworkOncePerRelease(t *testing.T) {
	p := newProject(t, ".")
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("GIT_TRACE", log)
	if got, err := p.run(t, t.Context(), p.options()); err != nil || len(got.Changelog) == 0 {
		t.Fatalf("Run = %+v, %v, want a branch and a CHANGELOG", got, err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"v0.7.0", "v0.8.0"} {
		n := 0
		for line := range strings.Lines(string(calls)) {
			if strings.Contains(line, "built-in: git ls-remote ") && strings.Contains(line, "refs/tags/"+tag+"^{}") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("ls-remote of %s ran %d times, want once", tag, n)
		}
	}
}

// Failures that are no refusal; the user reads the step and the message.
func TestFailures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, *project, *Options)
		want    []string
	}{
		{"TestNoNetwork", func(t *testing.T, p *project, _ *Options) {
			p.setConfig(t, config(filepath.Join(p.temp, "nowhere"), "v0.7.0"))
			p.commit(t, projconfig.Name)
		}, []string{"write the rules of v0.8.0: ", "ls-remote"}},
		{"TestSigningFailure", func(t *testing.T, p *project, _ *Options) {
			refreshtest.Git(t, p.top, "config", "commit.gpgsign", "true")
			refreshtest.Git(t, p.top, "config", "gpg.program", filepath.Join(p.temp, "no-gpg"))
		}, []string{"commit the new rules: git commit failed: ", "no-gpg"}},
		{"a rule file without a header", func(t *testing.T, p *project, _ *Options) {
			writeFile(t, filepath.Join(p.root, rulesFolder, "android-c.md"), "mine\n")
			p.commit(t, projconfig.Name, ".claude")
		}, []string{"write the rules of v0.8.0: ", "android-c.md has no GENERATED header"}},
		{"a config that is no TOML", func(t *testing.T, p *project, _ *Options) {
			p.setConfig(t, "ref = \n")
			p.commit(t, projconfig.Name)
		}, []string{"read the pin: buenzli.toml: "}},
		{"a lock on the name", func(t *testing.T, p *project, _ *Options) {
			writeFile(t, filepath.Join(p.top, ".git", "refs", "heads", filepath.FromSlash(branch080)+".lock"), "")
		}, []string{"make the branch " + branch080 + ": git update-ref failed: "}},
		{"a mover that returns no version", func(t *testing.T, p *project, o *Options) {
			refreshtest.Git(t, p.top, "rm", "-q", "--cached", projconfig.Name)
			refreshtest.Git(t, p.top, "commit", "-q", "-m", "no config")
			o.Movers = map[string]Mover{"other": &fakeMover{pin: "main"}}
		}, []string{"read the pin: ", "\"main\""}},
		{"no worktree", func(t *testing.T, _ *project, _ *Options) {
			fakegit.Install(t, fakegit.Rule{Sub: "add", Exit: 3})
		}, []string{"add a temporary worktree: git worktree failed: "}},
		{"no temp folder", func(_ *testing.T, p *project, o *Options) {
			o.TempDir = filepath.Join(p.temp, "missing")
		}, []string{"make a temp folder: "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProject(t, ".")
			o := p.options()
			tc.prepare(t, &p, &o)
			res, err := p.run(t, t.Context(), o)
			var r *Refused
			if err == nil || errors.As(err, &r) {
				t.Fatalf("Run = %+v, %v, want an error that is no *Refused", res, err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Run = %v, want it to hold %q", err, want)
				}
			}
		})
	}
}

func TestNoRepositoryToStartFrom(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	for _, tc := range []struct {
		name, want string
		prepare    func(t *testing.T, root string)
	}{
		{"TestNoGit: no program", "find the Git repository of ", func(t *testing.T, _ string) { t.Setenv("PATH", t.TempDir()) }},
		{"TestNoGit: no repository", "find the Git repository of ", func(t *testing.T, root string) {
			t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
		}},
		{"TestNoCommitYet", "find the commit to start from", func(t *testing.T, root string) { refreshtest.Git(t, root, "init", "-q") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, temp := t.TempDir(), t.TempDir()
			tc.prepare(t, root)
			_, err := Options{Version: "0.8.0", TempDir: temp}.Run(t.Context(), root, io.Discard)
			var r *Refused
			if err == nil || errors.As(err, &r) || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("Run = %v, want an error that starts with %q", err, tc.want)
			}
			if entries, rerr := os.ReadDir(temp); rerr != nil || len(entries) != 0 {
				t.Errorf("temp folder = %v, %v, want empty", entries, rerr)
			}
		})
	}
}

func TestDirtyTreeIsNamedNotTouched(t *testing.T) {
	for _, untracked := range []string{"normal", "no"} {
		t.Run("status.showUntrackedFiles="+untracked, func(t *testing.T) {
			p := newProject(t, ".")
			refreshtest.Git(t, p.top, "config", "status.showUntrackedFiles", untracked)
			p.setConfig(t, config(p.repo, "v0.7.0")+"# mine\n")
			writeFile(t, filepath.Join(p.root, rulesFolder, "android-a.md"), "staged\n")
			refreshtest.Git(t, p.top, "add", rulesFolder+"android-a.md")
			writeFile(t, filepath.Join(p.root, rulesFolder, "android-c.md"), "untracked\n")
			got, err := p.run(t, t.Context(), p.options())
			want := []string{rulesFolder + "android-a.md", rulesFolder + "android-c.md", "buenzli.toml"}
			slices.Sort(got.Dirty)
			if diff := cmp.Diff(want, got.Dirty); diff != "" || err != nil {
				t.Errorf("Run error %v, Dirty (-want +got):\n%s", err, diff)
			}
			if text := p.show(t, branch080, "buenzli.toml"); text != config(p.repo, "v0.8.0") {
				t.Errorf("buenzli.toml of the branch = %q, want the committed text with the new pin", text)
			}
		})
	}
}

// Hooks of Git's configuration that would stop the commit or write to the user's folder.
func TestConfigHooksOfTheProject(t *testing.T) {
	p := newProject(t, ".")
	for _, hook := range [][3]string{
		{"lint", "pre-commit", "exit 1"},
		{"log", "post-commit", "echo ran >> '" + filepath.ToSlash(filepath.Join(p.top, "committed.txt")) + "'"},
	} {
		refreshtest.Git(t, p.top, "config", "hook."+hook[0]+".event", hook[1])
		refreshtest.Git(t, p.top, "config", "hook."+hook[0]+".command", hook[2])
	}
	if got, err := p.run(t, t.Context(), p.options()); err != nil || got.Branch != branch080 {
		t.Errorf("Run = %+v, %v, want the branch", got, err)
	}
}

// A staged rename is named by both its paths, and the look at the working tree does not refresh the
// times in the user's index.
func TestDirtyRename(t *testing.T) {
	p := newProject(t, ".")
	refreshtest.Git(t, p.top, "mv", rulesFolder+"android-a.md", rulesFolder+"android-c.md")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(p.root, projconfig.Name), old, old); err != nil {
		t.Fatal(err)
	}
	got, err := p.run(t, t.Context(), p.options())
	slices.Sort(got.Dirty)
	if want := []string{rulesFolder + "android-a.md", rulesFolder + "android-c.md"}; err != nil || !slices.Equal(got.Dirty, want) {
		t.Errorf("Run error %v, Dirty = %q, want %q", err, got.Dirty, want)
	}
}

func TestPinOnlyInWorkingTree(t *testing.T) {
	p := newProject(t, ".")
	p.setConfig(t, config(p.repo, "v0.8.0"))
	got, err := p.run(t, t.Context(), p.options())
	if err != nil || got.Old != "v0.7.0" || got.Branch != branch080 {
		t.Errorf("Run = %+v, %v, want a refresh from the committed v0.7.0", got, err)
	}
}

func TestHandChangedRulesAreNoted(t *testing.T) {
	p := newProject(t, ".")
	path := filepath.Join(p.root, rulesFolder, "android-a.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data)+"mine\n")
	p.commit(t, projconfig.Name, ".claude")
	got, err := p.run(t, t.Context(), p.options())
	want := []string{"Changed by hand, now rewritten (read them in the diff): .claude/rules/android-a.md"}
	if diff := cmp.Diff(want, got.Notes); diff != "" || err != nil {
		t.Errorf("Run error %v, Notes (-want +got):\n%s", err, diff)
	}
}

// What only informs the user does not stop the refresh.
func TestLookupsThatFailAreNotes(t *testing.T) {
	p := newProject(t, ".")
	refreshtest.Git(t, p.playbook, "tag", "-d", "v0.7.0")
	refreshtest.Git(t, p.playbook, "rm", "-q", "CHANGELOG.md")
	refreshtest.Git(t, p.playbook, "commit", "-q", "-m", "no changelog")
	refreshtest.Git(t, p.playbook, "tag", "-f", "v0.8.0")
	got, err := p.run(t, t.Context(), p.options())
	if err != nil || got.Branch != branch080 || got.Changelog != nil || len(got.Notes) != 2 ||
		!strings.HasPrefix(got.Notes[0], "Whether rules were changed by hand is not known: ") ||
		!strings.HasPrefix(got.Notes[1], "The upgrading sections could not be read: ") {
		t.Errorf("Run = %+v, %v, want a branch and two notes", got, err)
	}
}

func TestRunsInsideALinkedWorktree(t *testing.T) {
	p := newProject(t, ".")
	linked := filepath.Join(filepath.Dir(p.top), "linked")
	refreshtest.Git(t, linked, "reset", "-q", "--hard", "main")
	main := refreshtest.Snapshot(t, p.top)
	p.top, p.root = linked, linked
	got, err := p.run(t, t.Context(), p.options())
	if err != nil || got.Branch != branch080 {
		t.Errorf("Run = %+v, %v, want the branch", got, err)
	}
	p.top = filepath.Join(filepath.Dir(linked), "repo")
	p.unchanged(t, main, got)
}

func TestSubfolderRoot(t *testing.T) {
	p := newProject(t, "apps/shop")
	// The relative repo of the pin means the user's folder, not the temporary one.
	p.setConfig(t, config(p.repo, "v0.7.0")+"# mine\n")
	got, err := p.run(t, t.Context(), p.options())
	if err != nil || got.Branch == branch080 || !strings.HasPrefix(got.Branch, branch080+"-apps-shop-") || got.Notes != nil {
		t.Fatalf("Run = %+v, %v, want a branch of its own and no note", got, err)
	}
	if !slices.Contains(got.Files, "apps/shop/.claude/rules/android-c.md") || !slices.Equal(got.Dirty, []string{"apps/shop/buenzli.toml"}) {
		t.Errorf("Files = %q, Dirty = %q, want both from the Git top", got.Files, got.Dirty)
	}
}

// Two refreshes that both found no branch: one makes it, the other is refused.
func TestTwoRunsMakeOneBranch(t *testing.T) {
	p := newProject(t, ".")
	before := refreshtest.Snapshot(t, p.top)
	var ready sync.WaitGroup
	ready.Add(2)
	var results [2]Result
	var errs [2]error
	var both sync.WaitGroup
	for i := range results {
		both.Add(1)
		go func() {
			defer both.Done()
			arrived := sync.OnceFunc(ready.Done)
			defer arrived() // a run that fails on its way must not leave the other one waiting
			o := p.options()
			o.After = func(s Step) {
				if s == StepWorktreeRemoved {
					arrived()
					ready.Wait()
				}
			}
			results[i], errs[i] = o.Run(t.Context(), p.root, io.Discard)
			if errs[i] != nil && !errors.As(errs[i], new(*Refused)) {
				t.Errorf("Run = %v, want a success or a *Refused", errs[i])
			}
		}()
	}
	both.Wait()
	won, lost := 0, 1
	if errs[0] != nil {
		won, lost = 1, 0
	}
	if errs[won] != nil || results[won].Branch != branch080 {
		t.Errorf("one Run = %+v, %v, want the branch", results[won], errs[won])
	}
	wantRefused(t, results[lost], errs[lost], "is there already")
	p.unchanged(t, before, results[won])
}

// fakeMover records the folders it gets and calls move, if set, in place of a move.
type fakeMover struct {
	pin   string   // "": it finds none
	roots []string // the folders Move was called with
	last  Move
	move  func(m Move) (Moved, error)
	err   error // returned by Pin
}

func (f *fakeMover) Pin(context.Context, refreshplan.Files, string) (refreshplan.Pin, bool, error) {
	return refreshplan.Pin{File: "pin.txt", Version: f.pin}, f.pin != "", f.err
}

func (f *fakeMover) Move(_ context.Context, m Move, _ io.Writer) (Moved, error) {
	f.roots, f.last = append(f.roots, m.Root), m
	return f.move(m)
}

// stackProject is a project whose buenzli.toml leaves the pin to the stack of the mover.
func stackProject(t *testing.T, f *fakeMover) (project, Options) {
	t.Helper()
	p := newProject(t, ".")
	p.setConfig(t, "stacks = [\"elixir\"]\ncore = false\n")
	p.commit(t, projconfig.Name)
	o := p.options()
	o.Movers = map[string]Mover{"none": &fakeMover{}, "stack": f}
	return p, o
}

func TestMoverSeesOnlyTheWorktree(t *testing.T) {
	f := &fakeMover{pin: "v0.7.0", move: func(m Move) (Moved, error) {
		if err := os.WriteFile(filepath.Join(m.Root, "not-named.txt"), nil, 0o600); err != nil {
			return Moved{}, err
		}
		return Moved{Paths: []string{"pin.txt"}, Notes: []Note{{Text: "a note"}}}, os.WriteFile(filepath.Join(m.Root, "pin.txt"), nil, 0o600)
	}}
	p, o := stackProject(t, f)
	t.Chdir(p.root)
	p.root = "." // the mover gets the absolute path
	got, err := p.run(t, t.Context(), o)
	if err != nil || !slices.Equal(got.Files, []string{"pin.txt"}) || !slices.Equal(got.Notes, []string{"a note"}) {
		t.Errorf("Run = %+v, %v, want only the named file and the note", got, err)
	}
	if len(f.roots) != 1 {
		t.Fatalf("folders of the mover = %q, want one", f.roots)
	}
	for _, root := range f.roots {
		if rel, err := filepath.Rel(p.temp, root); err != nil || !filepath.IsLocal(rel) || rel == "." {
			t.Errorf("folder of the mover = %q, want one below %s", root, p.temp)
		}
	}
	if want := (Move{Root: f.roots[0], UserRoot: p.top, Old: "v0.7.0", New: "v0.8.0"}); f.last != want {
		t.Errorf("Move = %+v, want %+v", f.last, want)
	}
}

func TestMoverFailures(t *testing.T) {
	refused := &Refused{Reason: "not this one", Steps: []string{"by hand"}}
	for _, tc := range []struct {
		name string
		move func(Move) (Moved, error)
		want string
	}{
		{"a refusal", func(Move) (Moved, error) { return Moved{}, refused }, "not this one"},
		{"no file named", func(m Move) (Moved, error) {
			return Moved{}, os.WriteFile(filepath.Join(m.Root, "x"), nil, 0o600)
		}, "commit the new rules: the move wrote no file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, o := stackProject(t, &fakeMover{pin: "v0.7.0", move: tc.move})
			if _, err := p.run(t, t.Context(), o); err == nil || err.Error() != tc.want {
				t.Errorf("Run = %v, want %q", err, tc.want)
			}
		})
	}
}
