package gitrun

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
)

func gitEnv(t *testing.T, ceiling string) {
	t.Helper()
	t.Setenv("GIT_CEILING_DIRECTORIES", ceiling)
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func initRepo(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=demo", "-c", "user.email=demo@example.invalid", "commit", "-q", "--allow-empty", "-m", "x"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func TestRunLiteralPathspecs(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	initRepo(t, dir)
	for _, name := range []string{"a.ex", "[ab].ex"} {
		_ = os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o644)
	}
	list := func(literal bool) string {
		out, _, code, err := Run(context.Background(), dir, []string{"ls-files", "--others", "--", "[ab].ex"}, 5*time.Second, literal)
		if err != nil || code != 0 {
			t.Fatalf("code %d err %v", code, err)
		}
		return strings.TrimSpace(string(out))
	}
	if got := list(true); got != "[ab].ex" {
		t.Errorf("literal: %q", got)
	}
	if got := list(false); !strings.Contains(got, "a.ex") {
		t.Errorf("glob: %q", got)
	}
}

// pathspecVars are the variables that change what a pathspec means (git(1), "Environment
// Variables"). A shell, or a git that runs a hook under --literal-pathspecs, hands them on.
var pathspecVars = []string{"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"}

// A pathspec means the same whatever the caller's environment says.
func TestRunPathspecEnv(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	initRepo(t, dir)
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.ex", "sub/a.ex", "sub/B.EX"} {
		putFile(t, filepath.Join(dir, name), "x\n")
	}
	for _, name := range append([]string{"none"}, pathspecVars...) {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "1")
			for literal, want := range map[bool]string{false: "sub/a.ex", true: ""} {
				out, errOut, code, err := Run(t.Context(), dir, []string{"ls-files", "--others", "--", "s*[ab].ex"}, 5*time.Second, literal)
				if got := strings.TrimSpace(string(out)); err != nil || code != 0 || got != want {
					t.Errorf("Run(literal %t) = %q, exit %d, %v (%s), want %q", literal, got, code, err, errOut, want)
				}
			}
		})
	}
}

func TestForeignEnvDropsPathspecVars(t *testing.T) {
	env := []string{"PATH=/bin"}
	for _, name := range pathspecVars {
		env = append(env, name+"=1")
	}
	if got := ForeignEnv(env); !slices.Equal(got, env[:1]) {
		t.Errorf("ForeignEnv(%q) = %q, want %q", env, got, env[:1])
	}
}

func TestRunNonZeroExitAndTimeout(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	if _, _, code, err := Run(context.Background(), dir, []string{"rev-parse", "HEAD"}, 5*time.Second, true); err != nil || code == 0 {
		t.Errorf("outside git: code %d err %v", code, err)
	}
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second})
	started := time.Now()
	_, _, _, err := Run(context.Background(), dir, []string{"status"}, 100*time.Millisecond, true)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err %v, want DeadlineExceeded", err)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("a hanging git was not cut off: %v", time.Since(started))
	}
}

// A timeout of 0 (or less) adds no bound: ctx alone bounds the call, so a git runs to its end, and
// a cancelled ctx still stops one that hangs.
func TestRunEnvTimeoutZeroIsCtxOnly(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	out, _, code, err := RunEnv(context.Background(), dir, nil, []string{"--version"}, 0)
	if err != nil || code != 0 || !strings.HasPrefix(string(out), "git version") {
		t.Fatalf("timeout 0: out %q, code %d, err %v", out, code, err)
	}
	fakegit.Install(t, fakegit.Rule{Sub: "*", Sleep: 30 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, _, _, err := RunEnv(ctx, dir, nil, []string{"status"}, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ctx deadline with timeout 0: err %v, want DeadlineExceeded", err)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("a hanging git was not cut off by ctx: %v", time.Since(started))
	}
}

func TestEnvDropsGitDirOnlyForALinkedWorktreeAdminDir(t *testing.T) {
	linked := t.TempDir()
	if err := os.WriteFile(filepath.Join(linked, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain := t.TempDir()
	has := func(env []string, kv string) bool {
		for _, e := range env {
			if e == kv {
				return true
			}
		}
		return false
	}
	got := ownEnv([]string{"A=1", "GIT_DIR=" + linked, "GIT_INDEX_FILE=/x/index"})
	if has(got, "GIT_DIR="+linked) || !has(got, "GIT_INDEX_FILE=/x/index") || !has(got, "A=1") {
		t.Fatalf("linked: %v", got)
	}
	if got := ownEnv([]string{"GIT_DIR=" + plain}); !has(got, "GIT_DIR="+plain) {
		t.Fatalf("separate git dir must stay: %v", got)
	}
	if got := ownEnv([]string{"GIT_DIR=" + linked, "GIT_WORK_TREE=/w"}); !has(got, "GIT_DIR="+linked) {
		t.Fatalf("with a work tree it stays: %v", got)
	}
	// a relative GIT_DIR is read against the process folder
	t.Chdir(filepath.Dir(linked))
	if got := ownEnv([]string{"GIT_DIR=" + filepath.Base(linked)}); has(got, "GIT_DIR="+filepath.Base(linked)) {
		t.Fatalf("relative linked: %v", got)
	}
}

// TestForeignEnvDropsGitLocalVars compares with the list of the installed git, so a variable that a
// newer git adds fails here.
func TestForeignEnvDropsGitLocalVars(t *testing.T) {
	gitEnv(t, t.TempDir())
	out, errOut, code, err := Run(t.Context(), t.TempDir(), []string{"rev-parse", "--local-env-vars"}, 5*time.Second, false)
	if err != nil || code != 0 {
		t.Fatalf("git rev-parse --local-env-vars: %v, exit %d: %s", err, code, errOut)
	}
	env := []string{"PATH=/bin", "GIT_AUTHOR_NAME=demo"}
	want := slices.Clone(env)
	for _, name := range strings.Fields(string(out)) {
		env = append(env, name+"=x")
		if name == "GIT_CONFIG_PARAMETERS" || name == "GIT_CONFIG_COUNT" {
			want = append(want, name+"=x")
		}
	}
	if got := ForeignEnv(env); !slices.Equal(got, want) {
		t.Errorf("ForeignEnv(%q) = %q, want %q", env, got, want)
	}
}

// An environment that holds only dropped variables stays non-nil: exec takes nil for "inherit all".
func TestForeignEnvIsNeverNil(t *testing.T) {
	for name, env := range map[string][]string{"nil": nil, "only dropped": {"GIT_DIR=/x"}} {
		t.Run(name, func(t *testing.T) {
			if got := ForeignEnv(env); got == nil || len(got) != 0 {
				t.Errorf("ForeignEnv(%q) = %#v, want empty and not nil", env, got)
			}
		})
	}
}

// TestForeignEnvKeepsConfig: settings given as `git -c` or GIT_CONFIG_COUNT (CI credentials) reach a
// call in a foreign repository.
func TestForeignEnvKeepsConfig(t *testing.T) {
	dir := realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	t.Setenv("GIT_CONFIG_PARAMETERS", "'demo.param=one'")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "demo.count")
	t.Setenv("GIT_CONFIG_VALUE_0", "two")
	for key, want := range map[string]string{"demo.param": "one\n", "demo.count": "two\n"} {
		t.Run(key, func(t *testing.T) {
			out, _, code, err := RunEnv(t.Context(), dir, ForeignEnv(os.Environ()), []string{"config", "--get", key}, 5*time.Second)
			if err != nil || code != 0 || string(out) != want {
				t.Errorf("git config --get %s = %q, exit %d, %v, want %q", key, out, code, err, want)
			}
		})
	}
}

// touched is a repository with one commit and two tracked files whose times are not the ones the
// index holds, so that a git that refreshes the index rewrites it. It returns the folder and the
// commit.
func touched(t *testing.T) (dir, base string) {
	t.Helper()
	dir = realTemp(t)
	gitEnv(t, filepath.Dir(dir))
	initRepo(t, dir)
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=demo", "-c", "user.email=demo@example.invalid", "commit", "-q", "-m", "files"}} {
		if args[0] == "add" {
			putFile(t, filepath.Join(dir, "a.go"), "package a\n")
			putFile(t, filepath.Join(dir, "b.go"), "package a\n")
		}
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	out, _, code, err := Run(t.Context(), dir, []string{"rev-parse", "HEAD"}, 5*time.Second, false)
	if err != nil || code != 0 {
		t.Fatalf("rev-parse HEAD: exit %d, %v", code, err)
	}
	old := time.Now().Add(-time.Hour) // TIME-01: a file time, so that the index holds another one
	for _, name := range []string{"a.go", "b.go"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	return dir, strings.TrimSpace(string(out))
}

func putFile(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A call through Run never writes the index: the write takes .git/index.lock, and a `git add` or
// `git commit` of the user that runs at that moment fails.
func TestRunLeavesIndexUntouched(t *testing.T) {
	for name, args := range map[string]func(base string) []string{
		"status":         func(string) []string { return []string{"status", "--porcelain"} },
		"diff HEAD":      func(string) []string { return []string{"diff", "HEAD"} },
		"numstat a base": func(base string) []string { return []string{"diff", "--numstat", base} },
	} {
		t.Run(name, func(t *testing.T) {
			dir, base := touched(t)
			index := filepath.Join(dir, ".git", "index")
			read := func() (string, time.Time) {
				data, err := os.ReadFile(index)
				if err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(index)
				if err != nil {
					t.Fatal(err)
				}
				return string(data), info.ModTime()
			}
			data, mtime := read()
			if _, errOut, code, err := Run(t.Context(), dir, args(base), 5*time.Second, false); err != nil || code != 0 {
				t.Fatalf("Run(%v): exit %d, %v: %s", args(base), code, err, errOut)
			}
			if after, afterTime := read(); after != data || !afterTime.Equal(mtime) {
				t.Errorf("Run(%v) wrote the index (bytes changed: %v, time %v, was %v)", args(base), after != data, afterTime, mtime)
			}
		})
	}
}

func TestNumstatPaths(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		want      []string
	}{
		{"text", "1\t2\ta.go\x00", []string{"a.go"}},
		{"binary", "-\t-\tb.bin\x00", []string{"b.bin"}},
		{"new empty file or mode", "0\t0\tnew.go\x00", []string{"new.go"}},
		{"tab and blank in the path", "1\t0\ta\tb c.go\x00", []string{"a\tb c.go"}},
		{"two rows", "1\t0\ta.go\x000\t1\tb.go\x00", []string{"a.go", "b.go"}},
		{"empty output", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NumstatPaths([]byte(tc.out)); !slices.Equal(got, tc.want) {
				t.Errorf("NumstatPaths(%q) = %q, want %q", tc.out, got, tc.want)
			}
		})
	}
}

func TestSubcommand(t *testing.T) {
	for want, args := range map[string][]string{
		"fetch":     {"-C", "/x", "fetch", "-q"},
		"add":       {"-c", "core.autocrlf=false", "add", "-A"},
		"rev-parse": {"rev-parse", "HEAD"},
	} {
		t.Run(want, func(t *testing.T) {
			if got := Subcommand(args); got != want {
				t.Errorf("Subcommand(%v) = %q, want %q", args, got, want)
			}
		})
	}
}

func TestOutput(t *testing.T) {
	dir := t.TempDir()
	env := ForeignEnv(os.Environ())
	out, err := Output(t.Context(), dir, env, []string{"--version"}, time.Minute)
	if err != nil || !strings.HasPrefix(out, "git version ") {
		t.Errorf("Output(--version) = %q, %v, want the version", out, err)
	}
	// the message is what a user reads
	_, err = Output(t.Context(), dir, env, []string{"-c", "a.b=c", "no-such-command"}, time.Minute)
	if want := "git no-such-command failed: git: 'no-such-command' is not a git command."; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("Output(no-such-command) error = %v, want it to start with %q", err, want)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Output(ctx, dir, env, []string{"--version"}, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("Output with a cancelled ctx: error = %v, want context.Canceled", err)
	}
}
