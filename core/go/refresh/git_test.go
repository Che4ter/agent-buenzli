package refresh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
)

// hookNames are hooks the Git calls of a refresh would run: worktree add, commit and update-ref.
var hookNames = []string{"post-checkout", "pre-commit", "prepare-commit-msg", "commit-msg", "post-commit",
	"post-index-change", "reference-transaction"}

// markingHooks writes hooks into repo that append their name to a marker file, and returns the
// hooks folder and the marker.
func markingHooks(t *testing.T, repo string) (hooks, marker string) {
	t.Helper()
	hooks = filepath.Join(repo, ".git", "hooks")
	marker = filepath.Join(t.TempDir(), "ran")
	if err := os.MkdirAll(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range hookNames {
		script := "#!/bin/sh\necho " + name + " >> '" + filepath.ToSlash(marker) + "'\n"
		if err := os.WriteFile(filepath.Join(hooks, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return hooks, marker
}

// writingCalls are the kinds of writing call a refresh makes, through run.
func writingCalls(t *testing.T, repo string, run func(dir string, args ...string)) {
	t.Helper()
	wt := filepath.Join(t.TempDir(), "wt")
	run(repo, "worktree", "add", "--detach", wt, "HEAD")
	run(wt, "commit", "--allow-empty", "-m", "x")
	run(repo, "update-ref", "refs/heads/made", "HEAD", "")
	run(repo, "worktree", "remove", "--force", wt)
}

// configHooks defines the hook name for every event of hookNames in the configuration that scope (a
// flag of `git config`) names; it appends to marker.
func configHooks(t *testing.T, repo, scope, name, marker string) {
	t.Helper()
	refreshtest.Git(t, repo, "config", scope, "hook."+name+".command", "echo "+name+" >> '"+filepath.ToSlash(marker)+"'; true")
	for _, event := range hookNames {
		refreshtest.Git(t, repo, "config", scope, "--add", "hook."+name+".event", event)
	}
}

// opened is one Git call in dir, opened for it.
func opened(ctx context.Context, dir string, args ...string) (string, error) {
	r, err := openRepository(ctx, dir)
	if err != nil {
		return "", err
	}
	return r.git(ctx, args...)
}

func TestHooksDoNotRun(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, repo, hooks, marker string) // settings that would run hooks
	}{
		{"the repository's hooks", func(*testing.T, string, string, string) {}},
		{"hooksPath from GIT_CONFIG_COUNT", func(t *testing.T, _, hooks, _ string) {
			t.Setenv("GIT_CONFIG_COUNT", "1")
			t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
			t.Setenv("GIT_CONFIG_VALUE_0", hooks)
		}},
		{"hooksPath from git -c of a parent", func(t *testing.T, _, hooks, _ string) {
			t.Setenv("GIT_CONFIG_PARAMETERS", "'core.hooksPath'='"+filepath.ToSlash(hooks)+"'")
		}},
		{"hooks in the repository's configuration", func(t *testing.T, repo, _, marker string) {
			configHooks(t, repo, "--local", "lint", marker)
			configHooks(t, repo, "--local", "Spell.check=de x", marker)
		}},
		{"a hook in the global configuration", func(t *testing.T, repo, _, marker string) {
			configHooks(t, repo, "--global", "lint", marker)
		}},
		{"a hook that git -c of a parent enables", func(t *testing.T, repo, _, marker string) {
			configHooks(t, repo, "--local", "lint", marker)
			t.Setenv("GIT_CONFIG_PARAMETERS", "'hook.lint.enabled'='true'")
		}},
		{"a hook in the configuration, and another repository in GIT_DIR", func(t *testing.T, repo, _, marker string) {
			configHooks(t, repo, "--local", "lint", marker)
			t.Setenv("GIT_DIR", filepath.Join(refreshtest.Fixture(t), ".git"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := refreshtest.Fixture(t)
			hooks, marker := markingHooks(t, repo)
			tc.setup(t, repo, hooks, marker)
			writingCalls(t, repo, func(dir string, args ...string) {
				t.Helper()
				if _, err := opened(t.Context(), dir, args...); err != nil {
					t.Fatal(err)
				}
			})
			if got, err := os.ReadFile(marker); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("hooks ran: %q (%v)", got, err)
			}
		})
	}
}

// The project's own tools run between the first Git call and the commit, and can bring a hook.
func TestHookThatTheMoveBrings(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	p, o := stackProject(t, nil)
	o.Movers["stack"] = &fakeMover{pin: "v0.7.0", move: func(m Move) (Moved, error) {
		configHooks(t, p.top, "--global", "brought", marker)
		return Moved{Paths: []string{"pin.txt"}}, os.WriteFile(filepath.Join(m.Root, "pin.txt"), nil, 0o600)
	}}
	if got, err := p.run(t, t.Context(), o); err != nil || got.Branch != branch080 {
		t.Errorf("Run = %+v, %v, want the branch", got, err)
	}
	if got, err := os.ReadFile(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("hooks ran: %q (%v)", got, err)
	}
}

// A line end in a folder's name does not mix up the answers about the place.
func TestLookInAFolderWithALineEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no line end in a name")
	}
	repo := refreshtest.Fixture(t)
	root := filepath.Join(repo, "a\nb")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(refreshtest.Git(t, repo, "rev-parse", "HEAD"))
	top := strings.TrimSpace(refreshtest.Git(t, repo, "rev-parse", "--show-toplevel"))
	want := place{root: root, top: top, rel: "a\nb", head: head, on: "main"}
	if got, err := look(t.Context(), root); err != nil || got != want {
		t.Errorf("look = %+v, %v, want %+v", got, err, want)
	}
}

// The control of TestHooksDoNotRun: the same hooks do run for a plain git.
func TestMarkingHooksRun(t *testing.T) {
	wantRan := func(t *testing.T, repo, marker string, names ...string) {
		t.Helper()
		writingCalls(t, repo, func(dir string, args ...string) { t.Helper(); refreshtest.Git(t, dir, args...) })
		got, err := os.ReadFile(marker)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if !strings.Contains(string(got), name) {
				t.Errorf("hook %s did not run: %q", name, got)
			}
		}
	}
	t.Run("in the hooks folder", func(t *testing.T) {
		repo := refreshtest.Fixture(t)
		_, marker := markingHooks(t, repo)
		wantRan(t, repo, marker, "post-checkout", "pre-commit", "commit-msg", "post-commit", "reference-transaction")
	})
	t.Run("in the configuration", func(t *testing.T) {
		repo, marker := refreshtest.Fixture(t), filepath.Join(t.TempDir(), "ran")
		gitruntest.NeedConfigHooks(t, repo)
		configHooks(t, repo, "--local", "lint", marker)
		configHooks(t, repo, "--local", "Spell.check=de x", marker)
		configHooks(t, repo, "--global", "everywhere", marker)
		wantRan(t, repo, marker, "lint", "Spell.check=de x", "everywhere")
	})
}

// In a partial clone the plan's read of a file fetches it, and Git starts hooks for a fetch.
func TestPlanOfAPartialCloneRunsNoHook(t *testing.T) {
	origin := refreshtest.Fixture(t)
	if err := os.WriteFile(filepath.Join(origin, "buenzli.toml"), []byte("stacks = []\nrepo = \"x\"\nref = \"v0.7.0\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refreshtest.Git(t, origin, "add", "buenzli.toml")
	refreshtest.Git(t, origin, "commit", "-qm", "pin")
	refreshtest.Git(t, origin, "config", "uploadpack.allowFilter", "true")
	clone := func() (dir, marker string) {
		t.Helper()
		dir = filepath.Join(t.TempDir(), "clone")
		url := "file://" + filepath.ToSlash(origin)
		if runtime.GOOS == "windows" {
			url = "file:///" + filepath.ToSlash(origin)
		}
		refreshtest.Git(t, origin, "clone", "-q", "--no-checkout", "--filter=blob:none", url, dir)
		_, marker = markingHooks(t, dir)
		return dir, marker
	}
	control, marker := clone()
	refreshtest.Git(t, control, "show", "HEAD:buenzli.toml")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the control: no hook ran for a read that fetches: %v", err)
	}
	dir, marker := clone()
	at, err := look(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	top, err := openRepository(t.Context(), at.top)
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := (Options{}).plan(t.Context(), top, at, "v0.8.0"); err != nil || plan.Pin.Version != "v0.7.0" {
		t.Errorf("plan = %+v, %v, want the pin v0.7.0", plan, err)
	}
	if got, err := os.ReadFile(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("hooks ran: %q (%v)", got, err)
	}
}

// A configuration that Git cannot read ends the call: whether it holds hooks is not known.
func TestUnreadableHookSettings(t *testing.T) {
	repo := refreshtest.Fixture(t)
	fakegit.Install(t, fakegit.Rule{Sub: "config", Exit: 3})
	if _, err := openRepository(t.Context(), repo); !errors.Is(err, gitrun.ErrConfig) || !strings.HasPrefix(err.Error(), "open the repository of "+repo+": git cannot read its configuration: ") {
		t.Errorf("openRepository = %v, want an error that names the configuration", err)
	}
}

// No automatic maintenance is left running behind a refresh, and no prompt waits for an answer.
func TestGitSettings(t *testing.T) {
	repo := refreshtest.Fixture(t)
	refreshtest.Git(t, repo, "config", "gc.auto", "1")
	refreshtest.Git(t, repo, "config", "maintenance.auto", "true")
	refreshtest.Git(t, repo, "config", "core.fsmonitor", "true")
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	for _, name := range []string{"GIT_GLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		t.Setenv(name, "1")
	}
	for _, tc := range []struct {
		name, want string
		args       []string
	}{
		{"gc.auto", "0\n", []string{"config", "--get", "gc.auto"}},
		{"maintenance.auto", "false\n", []string{"config", "--get", "maintenance.auto"}},
		{"core.fsmonitor", "false\n", []string{"config", "--get", "core.fsmonitor"}},
		{"core.hooksPath", os.DevNull + "\n", []string{"config", "--get", "core.hooksPath"}},
		{"GIT_TERMINAL_PROMPT", "0\n", []string{"-c", `alias.prompt=!echo "$GIT_TERMINAL_PROMPT"`, "prompt"}},
		{"a path is no pattern", "", []string{"ls-files", "--", "*.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := opened(t.Context(), repo, tc.args...)
			if err != nil || got != tc.want {
				t.Errorf("git(%q) = %q, %v, want %q, nil", tc.args, got, err, tc.want)
			}
		})
	}
}

// A git hook's variables name its repository; the refresh works on the folder it is given.
func TestForeignGitEnv(t *testing.T) {
	repo, other := refreshtest.Fixture(t), refreshtest.Fixture(t)
	before := refreshtest.Snapshot(t, other)
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	t.Setenv("GIT_WORK_TREE", other)
	for _, args := range [][]string{{"add", "untracked.txt"}, {"commit", "-m", "added"}} {
		if _, err := opened(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	if diff := cmp.Diff(before, refreshtest.Snapshot(t, other)); diff != "" {
		t.Errorf("the other repository changed (-before +after):\n%s", diff)
	}
	top, err := opened(t.Context(), repo, "log", "-1", "--format=%s")
	if err != nil || top != "added\n" {
		t.Errorf("last commit of the given folder = %q, %v, want \"added\\n\"", top, err)
	}
}

func TestGitFailures(t *testing.T) {
	repo := refreshtest.Fixture(t)
	t.Run("git's message and the subcommand", func(t *testing.T) {
		out, err := opened(t.Context(), repo, "--no-optional-locks", "-c", "x.y=z", "rev-parse", "--verify", "no-such-ref")
		if out != "" || err == nil || !strings.HasPrefix(err.Error(), "git rev-parse failed: fatal: ") || strings.HasSuffix(err.Error(), "\n") {
			t.Errorf("git = %q, %v, want git rev-parse failed: fatal: ...", out, err)
		}
	})
	t.Run("a cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		r, err := openRepository(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		_, err = r.git(ctx, "--no-optional-locks", "rev-parse", "HEAD")
		if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "git rev-parse: ") {
			t.Errorf("git = %v, want git rev-parse: context canceled", err)
		}
	})
}
