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
