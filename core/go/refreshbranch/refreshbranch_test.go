package refreshbranch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
)

func TestName(t *testing.T) {
	const top = "buenzli/refresh-v0.8.0"
	for _, tc := range []struct{ name, version, rel, want string }{
		{"the top", "0.8.0", "", top},
		{"the top as a dot", "0.8.0", ".", top},
		{"a version with v", "v0.8.0", "", top},
		{"a plain folder", "0.8.0", "api", top + "-api"},
		{"a folder with a trailing slash", "0.8.0", "api/", top + "-api"},
		{"dots and dashes kept", "0.8.0", "a.b-1", top + "-a.b-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Name(tc.version, tc.rel); got != tc.want {
				t.Errorf("Name(%q, %q) = %q, want %q", tc.version, tc.rel, got, tc.want)
			}
		})
	}
}

// A folder whose name had to change ends with a hash of its path, so folders that make the same
// slug get names of their own; git accepts every name.
func TestNameOfChangedFolders(t *testing.T) {
	repo := refreshtest.Fixture(t)
	long := strings.Repeat("x", 300)
	rels := []string{"a/b", "a-b", "a b", "a_b", "A-b", "a..b", "a...b", "a.", "x.lock", "a/.hidden", "é", "a~^:?*[\\b", "@{x}", long, long + "y", "-"}
	hashed := regexp.MustCompile(`-[0-9a-f]{8}$`)
	seen := map[string]string{}
	for _, rel := range rels {
		name := Name("0.8.0", rel)
		if other, ok := seen[name]; ok {
			t.Errorf("Name(%q) = Name(%q) = %q, want two names", rel, other, name)
		}
		seen[name] = rel
		if rel != "a-b" && rel != "-" && !hashed.MatchString(name) {
			t.Errorf("Name(%q) = %q, want a hash at the end", rel, name)
		}
		if len(name) > 140 {
			t.Errorf("Name(%q) has %d bytes, want at most 140", rel, len(name))
		}
		refreshtest.Git(t, repo, "check-ref-format", "--branch", name)
		refreshtest.Git(t, repo, "branch", name) // a ref file of this name can be made
	}
}

func TestExists(t *testing.T) {
	const name = "buenzli/refresh-v0.8.0"
	for _, tc := range []struct {
		label string
		ref   string // the one ref to make; "" for none
		want  bool
	}{
		{"neither", "", false},
		{"local", "refs/heads/" + name, true},
		{"remote-tracking", "refs/remotes/origin/" + name, true},
		{"a remote with a slash", "refs/remotes/team/fork/" + name, true},
		{"a remote branch that ends the same", "refs/remotes/origin/wip/" + name, false},
		{"a local branch that ends the same", "refs/heads/wip/" + name, false},
		{"a local branch that starts the same", "refs/heads/" + name + "-api", false},
		{"a remote branch that starts the same", "refs/remotes/origin/" + name + "-api", false},
		{"a local branch below the name", "refs/heads/" + name + "/x", false},
		{"a tag of the name", "refs/tags/" + name, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			repo := refreshtest.Fixture(t)
			for _, remote := range []string{"origin", "team/fork"} {
				refreshtest.Git(t, repo, "config", "remote."+remote+".url", "../elsewhere")
			}
			if tc.ref != "" {
				refreshtest.Git(t, repo, "update-ref", tc.ref, "HEAD")
			}
			got, err := Exists(t.Context(), repo, name)
			if err != nil || got != tc.want {
				t.Errorf("Exists with %q = %v, %v, want %v, nil", tc.ref, got, err, tc.want)
			}
		})
	}
}

// Any patch of the minor counts, for the same folder only.
func TestFindMinor(t *testing.T) {
	for _, tc := range []struct {
		label, ref, rel string
		want            string
	}{
		{"this version", "refs/heads/buenzli/refresh-v0.8.2", "", "buenzli/refresh-v0.8.2"},
		{"an earlier patch", "refs/heads/buenzli/refresh-v0.8.0", "", "buenzli/refresh-v0.8.0"},
		{"a remote's", "refs/remotes/origin/buenzli/refresh-v0.8.11", "", "buenzli/refresh-v0.8.11"},
		{"a folder's", "refs/heads/buenzli/refresh-v0.8.0-api", "api", "buenzli/refresh-v0.8.0-api"},
		{"a folder's hashed name", "refs/heads/" + Name("0.8.0", "a/b"), "a/b", Name("0.8.0", "a/b")},
		{"another minor", "refs/heads/buenzli/refresh-v0.7.0", "", ""},
		{"a minor that starts the same", "refs/heads/buenzli/refresh-v0.81.0", "", ""},
		{"another folder's", "refs/heads/buenzli/refresh-v0.8.0-api", "", ""},
		{"the top's for a folder", "refs/heads/buenzli/refresh-v0.8.0", "api", ""},
		{"a folder that ends the same", "refs/heads/buenzli/refresh-v0.8.0-my-api", "api", ""},
		{"no patch", "refs/heads/buenzli/refresh-v0.8.x", "", ""},
		{"a branch that ends the same", "refs/heads/wip/buenzli/refresh-v0.8.0", "", ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			repo := refreshtest.Fixture(t)
			refreshtest.Git(t, repo, "config", "remote.origin.url", "../elsewhere")
			refreshtest.Git(t, repo, "update-ref", tc.ref, "HEAD")
			got, err := FindMinor(t.Context(), repo, "v0.8.2", tc.rel)
			if err != nil || got != tc.want {
				t.Errorf("FindMinor(v0.8.2, %q) with %s = %q, %v, want %q, nil", tc.rel, tc.ref, got, err, tc.want)
			}
		})
	}
}

// Which branch beside the refresh branch counts as the place of its merge: a default branch only, as
// any other can be work that was started from the refresh branch. The current branch is `main` where
// the case names no other.
func TestMergedElsewhere(t *testing.T) {
	const name = "buenzli/refresh-v0.8.0"
	for _, tc := range []struct {
		label string
		on    string   // the current branch, at the commit before the refresh; "" for main
		refs  []string // refs at the commit of the refresh branch
		want  string   // Merge.Into
	}{
		{"nowhere", "", nil, ""},
		{"its own remote-tracking refs", "", []string{"refs/remotes/origin/" + name, "refs/remotes/team/fork/" + name}, ""},
		{"a tag", "", []string{"refs/tags/v1"}, ""},
		{"another refresh branch made on top of it", "", []string{"refs/heads/" + name + "-api", "refs/remotes/origin/" + name + "-api"}, ""},
		{"a remote-tracking ref of its name whose remote is gone", "", []string{"refs/remotes/gone/" + name}, ""},
		{"a local branch that is no default", "", []string{"refs/heads/topic"}, ""},
		{"a remote branch that is no default", "", []string{"refs/remotes/origin/topic"}, ""},
		{"a branch whose name ends in main", "work", []string{"refs/heads/wip/main", "refs/remotes/origin/wip/main"}, ""},
		{"main before the others", "work", []string{"refs/heads/a", "refs/heads/main", "refs/remotes/origin/main"}, "main"},
		{"main of the remote alone", "work", []string{"refs/heads/a", "refs/remotes/origin/a", "refs/remotes/origin/main"}, "origin/main"},
		{"master", "work", []string{"refs/heads/a", "refs/heads/master"}, "master"},
		{"the remote's default branch before main", "work", []string{"refs/heads/main", "refs/heads/trunk", "refs/remotes/team/fork/trunk"}, "trunk"},
		{"the remote's default branch not merged here", "work", []string{"refs/heads/main", "refs/remotes/team/fork/trunk"}, "team/fork/trunk"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			repo := refreshtest.Fixture(t)
			for _, remote := range []string{"origin", "team/fork"} {
				refreshtest.Git(t, repo, "config", "remote."+remote+".url", "../elsewhere")
			}
			if tc.on != "" {
				refreshtest.Git(t, repo, "checkout", "-q", "-b", tc.on)
			}
			refreshtest.CommitBranch(t, repo, name)
			for _, ref := range tc.refs {
				refreshtest.Git(t, repo, "update-ref", ref, name)
				if ref == "refs/remotes/team/fork/trunk" {
					refreshtest.Git(t, repo, "symbolic-ref", "refs/remotes/team/fork/HEAD", ref)
				}
			}
			got, err := Merged(t.Context(), repo, name)
			if want := (Merge{Into: tc.want}); err != nil || got != want {
				t.Errorf("Merged with %q = %+v, %v, want %+v, nil", tc.refs, got, err, want)
			}
		})
	}
}

// Where HEAD holds the commit, on a branch or on none, no other branch is named.
func TestMergedHere(t *testing.T) {
	const name = "buenzli/refresh-v0.8.0"
	for _, detached := range []bool{false, true} {
		repo := refreshtest.Fixture(t)
		commit := refreshtest.CommitBranch(t, repo, name)
		refreshtest.Git(t, repo, "branch", "topic", commit)
		if detached {
			refreshtest.Git(t, repo, "checkout", "-q", "--detach")
		}
		refreshtest.Git(t, repo, "update-ref", "HEAD", commit)
		if got, err := Merged(t.Context(), repo, name); err != nil || got != (Merge{Here: true}) {
			t.Errorf("Merged with HEAD detached %v = %+v, %v, want Here, nil", detached, got, err)
		}
	}
}

// The advice speaks of the branch wherever it is, so a commit that only one of its refs has counts:
// here the remote's has one more than the local one.
func TestMergedOfEveryRef(t *testing.T) {
	const (
		name   = "buenzli/refresh-v0.8.0"
		remote = "refs/remotes/origin/" + name
	)
	for _, tc := range []struct {
		label      string
		here, main string // what HEAD and main hold; "" for neither ref
		want       Merge
	}{
		{"HEAD holds the local one", name, "", Merge{}},
		{"HEAD holds both", remote, "", Merge{Here: true}},
		{"main holds the local one", "", name, Merge{}},
		{"main holds both", "", remote, Merge{Into: "main"}},
		// a refresh commit that HEAD holds and undid does not come back with main
		{"HEAD holds the local one, main both", name, remote, Merge{}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			repo := refreshtest.Fixture(t)
			refreshtest.Git(t, repo, "config", "remote.origin.url", "../elsewhere")
			refreshtest.Git(t, repo, "checkout", "-q", "-b", "work")
			refreshtest.CommitBranch(t, repo, name)
			refreshtest.CommitOn(t, repo, name, remote)
			if tc.main != "" {
				refreshtest.CommitOn(t, repo, tc.main, "refs/heads/main")
			}
			if tc.here != "" {
				refreshtest.CommitOn(t, repo, tc.here, "HEAD")
			}
			if got, err := Merged(t.Context(), repo, name); err != nil || got != tc.want {
				t.Errorf("Merged = %+v, %v, want %+v, nil", got, err, tc.want)
			}
		})
	}
}

func TestMergedWithoutTheBranch(t *testing.T) {
	if got, err := Merged(t.Context(), refreshtest.Fixture(t), "buenzli/refresh-v0.8.0"); err != nil || got != (Merge{}) {
		t.Errorf("Merged = %+v, %v, want the zero value, nil", got, err)
	}
}

// The branch may be known only by its remote-tracking ref, and a branch that went on after the
// merge holds the commit too.
func TestMergedOfARemoteBranch(t *testing.T) {
	const name = "buenzli/refresh-v0.8.0"
	repo := refreshtest.Fixture(t)
	refreshtest.Git(t, repo, "config", "remote.origin.url", "../elsewhere")
	refreshtest.Git(t, repo, "checkout", "-q", "-b", "work")
	refreshtest.CommitBranch(t, repo, name)
	refreshtest.Git(t, repo, "update-ref", "refs/remotes/origin/"+name, name)
	refreshtest.Git(t, repo, "branch", "-q", "-D", name)
	later := refreshtest.Git(t, repo, "commit-tree", "-p", "origin/"+name, "-m", "later", "HEAD^{tree}")
	refreshtest.Git(t, repo, "update-ref", "refs/heads/main", strings.TrimSpace(later))
	if got, err := Merged(t.Context(), repo, name); err != nil || got != (Merge{Into: "main"}) {
		t.Errorf("Merged = %+v, %v, want main, nil", got, err)
	}
}

func TestMergedOfACancelledContext(t *testing.T) {
	repo := refreshtest.Fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := Merged(ctx, repo, "buenzli/refresh-v0.8.0")
	if got != (Merge{}) || !errors.Is(err, context.Canceled) {
		t.Errorf("Merged = %+v, %v, want the zero value, context.Canceled", got, err)
	}
}

// Another session can make the branch after Exists said no: the answer is the branch, never its file as
// one that Git cannot read.
func TestInTheWayOfABranchMadeMeanwhile(t *testing.T) {
	const name = "buenzli/refresh-v0.8.0"
	for _, packed := range []bool{false, true} {
		repo := refreshtest.Fixture(t)
		refreshtest.CommitBranch(t, repo, name)
		if packed {
			refreshtest.Git(t, repo, "pack-refs", "--all")
		}
		if got, err := InTheWay(t.Context(), repo, name); err != nil || got != (Obstacle{Ref: "refs/heads/" + name}) {
			t.Errorf("InTheWay, packed %v = %+v, %v, want the branch without a file, nil", packed, got, err)
		}
	}
}

func TestExistsOfACancelledContext(t *testing.T) {
	repo := refreshtest.Fixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err := Exists(ctx, repo, "buenzli/refresh-v0.8.0")
	if got || !errors.Is(err, context.Canceled) {
		t.Errorf("Exists = %v, %v, want false, context.Canceled", got, err)
	}
}

// A hook's GIT_DIR does not lead the lookup to another repository.
func TestExistsIgnoresGitDir(t *testing.T) {
	const name = "buenzli/refresh-v0.8.0"
	repo, other := refreshtest.Fixture(t), refreshtest.Fixture(t)
	refreshtest.Git(t, repo, "branch", name)
	t.Setenv("GIT_DIR", other+string(os.PathSeparator)+".git")
	got, err := Exists(t.Context(), repo, name)
	if err != nil || !got {
		t.Errorf("Exists = %v, %v, want true, nil", got, err)
	}
}

func TestExistsOutsideARepository(t *testing.T) {
	refreshtest.Fixture(t) // the isolated Git config
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	got, err := Exists(t.Context(), dir, "buenzli/refresh-v0.8.0")
	if got || err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("Exists = %v, %v, want false and git's message", got, err)
	}
}

// A failing Git call is an error, also when the other call of the lookup would answer: each setting
// is one that only the named subcommand refuses.
func TestExistsOfAFailingCall(t *testing.T) {
	const name = "buenzli/refresh-v0.8.0"
	for _, tc := range []struct{ subcommand, key string }{
		{"remote", "remote.origin.prune"},
		{"for-each-ref", "core.quotepath"},
	} {
		t.Run(tc.subcommand, func(t *testing.T) {
			repo := refreshtest.Fixture(t)
			refreshtest.Git(t, repo, "branch", name)
			// Appended to the file: `git config` itself would read the broken value.
			config := filepath.Join(repo, ".git", "config")
			data, err := fileio.Read(config, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			section, key := tc.key[:strings.LastIndex(tc.key, ".")], tc.key[strings.LastIndex(tc.key, ".")+1:]
			if s, sub, ok := strings.Cut(section, "."); ok {
				section = s + ` "` + sub + `"`
			}
			data = append(data, "["+section+"]\n\t"+key+" = x\n"...)
			if err := os.WriteFile(config, data, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := Exists(t.Context(), repo, name)
			if want := "git " + tc.subcommand + " failed: "; got || err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("Exists = %v, %v, want false and %q", got, err, want)
			}
		})
	}
}
