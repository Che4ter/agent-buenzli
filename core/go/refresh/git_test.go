package refresh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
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
				if _, err := git(t.Context(), dir, args...); err != nil {
					t.Fatal(err)
				}
			})
			if got, err := os.ReadFile(marker); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("hooks ran: %q (%v)", got, err)
			}
		})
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
		needConfigHooks(t, repo)
		configHooks(t, repo, "--local", "lint", marker)
		configHooks(t, repo, "--local", "Spell.check=de x", marker)
		configHooks(t, repo, "--global", "everywhere", marker)
		wantRan(t, repo, marker, "lint", "Spell.check=de x", "everywhere")
	})
}

// needConfigHooks skips the test when this Git knows no hooks in its configuration (before 2.54).
func needConfigHooks(t *testing.T, repo string) {
	t.Helper()
	const usage = 129 // the exit code for an unknown subcommand; no hook is 1
	_, _, code, err := gitrun.RunEnv(t.Context(), repo, nil, []string{"hook", "list", "pre-commit"}, gitTimeout)
	if err != nil {
		t.Fatal(err)
	}
	if code == usage {
		t.Skip("this Git has no hooks in its configuration")
	}
}

// A configuration that Git cannot read ends the call: whether it holds hooks is not known.
func TestUnreadableHookSettings(t *testing.T) {
	repo := refreshtest.Fixture(t)
	fakegit.Install(t, fakegit.Rule{Sub: "config", Exit: 3})
	if out, err := git(t.Context(), repo, "rev-parse", "HEAD"); err == nil || !strings.HasPrefix(err.Error(), "git rev-parse: look for hooks in Git's configuration: ") {
		t.Errorf("git = %q, %v, want an error that names the look for hooks", out, err)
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
			got, err := git(t.Context(), repo, tc.args...)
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
		if _, err := git(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	if diff := cmp.Diff(before, refreshtest.Snapshot(t, other)); diff != "" {
		t.Errorf("the other repository changed (-before +after):\n%s", diff)
	}
	top, err := git(t.Context(), repo, "log", "-1", "--format=%s")
	if err != nil || top != "added\n" {
		t.Errorf("last commit of the given folder = %q, %v, want \"added\\n\"", top, err)
	}
}

func TestGitFailures(t *testing.T) {
	repo := refreshtest.Fixture(t)
	t.Run("git's message and the subcommand", func(t *testing.T) {
		out, err := git(t.Context(), repo, "--no-optional-locks", "-c", "x.y=z", "rev-parse", "--verify", "no-such-ref")
		if out != "" || err == nil || !strings.HasPrefix(err.Error(), "git rev-parse failed: fatal: ") || strings.HasSuffix(err.Error(), "\n") {
			t.Errorf("git = %q, %v, want git rev-parse failed: fatal: ...", out, err)
		}
	})
	t.Run("a cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := git(ctx, repo, "--no-optional-locks", "rev-parse", "HEAD")
		if !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "git rev-parse: ") {
			t.Errorf("git = %v, want git rev-parse: context canceled", err)
		}
	})
}
