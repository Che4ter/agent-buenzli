package changes

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/internal/fakegit"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// gitIn runs real git in dir with an isolated configuration.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := gitCommand(dir, args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// gitCommand is a git in dir with an identity of its own and no settings of the user.
func gitCommand(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=demo", "GIT_AUTHOR_EMAIL=demo@example.invalid",
		"GIT_COMMITTER_NAME=demo", "GIT_COMMITTER_EMAIL=demo@example.invalid")
	return cmd
}

// gitConflict runs a git that must stop at a conflict and not for another reason.
func gitConflict(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := gitCommand(dir, args...).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("git %v: %v, want a conflict\n%s", args, err, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repo makes a resolved project folder holding files, committed when there are any.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "demo_app")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q")
	for name, text := range files {
		write(t, filepath.Join(root, name), text)
	}
	if len(files) > 0 {
		gitIn(t, root, "add", "-A")
		gitIn(t, root, "commit", "-q", "-m", "init")
	}
	return root
}

func numbered(count int) string {
	var b strings.Builder
	for n := 1; n <= count; n++ {
		fmt.Fprintf(&b, "line %d\n", n)
	}
	return b.String()
}

func set(ns ...int) map[int]bool {
	out := map[int]bool{}
	for _, n := range ns {
		out[n] = true
	}
	return out
}

func equalSet(a, b map[int]bool) bool { return maps.Equal(a, b) }

func wantLines(t *testing.T, got map[int]bool, all bool, err error, want map[int]bool) {
	t.Helper()
	if err != nil || all || !equalSet(got, want) {
		t.Errorf("got %v all=%v err=%v, want %v", got, all, err, want)
	}
}

func wantAll(t *testing.T, got map[int]bool, all bool, err error) {
	t.Helper()
	if err != nil || !all {
		t.Errorf("got %v all=%v err=%v, want the whole file", got, all, err)
	}
}

// new_texts (Claude Edit/MultiEdit)

func TestNewTextLinesFound(t *testing.T) {
	text := "a\nb\nc\nd\ne\n"
	if got, all := LinesFromNewTexts(text, []string{"c\nd"}); all || !equalSet(got, set(3, 4)) {
		t.Errorf("c/d: %v %v", got, all)
	}
	if got, all := LinesFromNewTexts(text, []string{"a", "e\n"}); all || !equalSet(got, set(1, 5, 6)) {
		t.Errorf("a, e: %v %v", got, all)
	}
}

func TestNewTextMissingMeansWholeFile(t *testing.T) {
	// reformatted after the edit: the new text is gone, so every line counts
	if _, all := LinesFromNewTexts("a\nb\n", []string{"b", "zzz"}); !all {
		t.Error("a missing new text must mean the whole file")
	}
}

func TestEmptyNewTextsChangeNothing(t *testing.T) {
	got, all := LinesFromNewTexts("a\nb\n", []string{"", ""})
	if all || got == nil || len(got) != 0 {
		t.Errorf("got %v %v, want an empty set", got, all)
	}
}

func TestRepeatedNewTextAllOccurrences(t *testing.T) {
	if got, all := LinesFromNewTexts("x\nfoo\ny\nfoo\nfoo\n", []string{"foo"}); all || !equalSet(got, set(2, 4, 5)) {
		t.Errorf("got %v %v", got, all)
	}
}

func TestOverlappingOccurrencesAreAllCounted(t *testing.T) {
	// the search restarts one character after the previous hit
	if got, all := LinesFromNewTexts("aaa\n", []string{"aa"}); all || !equalSet(got, set(1)) {
		t.Errorf("got %v %v", got, all)
	}
	if got, all := LinesFromNewTexts("ééé\nx\n", []string{"éé"}); all || !equalSet(got, set(1)) {
		t.Errorf("multibyte: %v %v", got, all)
	}
}

// diff against HEAD (Write, apply_patch, shell)

func TestDiffHunksSinceHeadStagedAndUnstaged(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(10)})
	path := filepath.Join(root, "lib/a.ex")
	lines := strings.SplitAfter(numbered(10), "\n")
	lines[2] = "staged 3\n"
	write(t, path, strings.Join(lines, ""))
	gitIn(t, root, "add", "lib/a.ex")
	lines[7] = "unstaged 8\n"
	lines = slices.Insert(lines, 8, "inserted 9\n")
	write(t, path, strings.Join(lines, ""))
	got, all, err := LinesSinceHead(context.Background(), root, path, 5*time.Second)
	wantLines(t, got, all, err, set(3, 8, 9))
}

// A pathspec setting of the caller's environment that git refuses beside --literal-pathspecs must
// not turn every line of the file into a changed one.
func TestLinesSinceHeadPathspecEnv(t *testing.T) {
	for _, name := range []string{"GIT_GLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{"lib/a.ex": numbered(6)})
			path := filepath.Join(root, "lib/a.ex")
			write(t, path, numbered(7))
			t.Setenv(name, "1")
			got, all, err := LinesSinceHead(context.Background(), root, path, 5*time.Second)
			wantLines(t, got, all, err, set(7))
		})
	}
}

func TestDeletedLinesAddNothing(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(6)})
	path := filepath.Join(root, "lib/a.ex")
	lines := strings.SplitAfter(numbered(6), "\n")
	lines = slices.Delete(lines, 1, 3)
	write(t, path, strings.Join(lines, ""))
	got, all, err := LinesSinceHead(context.Background(), root, path, 5*time.Second)
	wantLines(t, got, all, err, set())
	lines[3] = "changed\n"
	write(t, path, strings.Join(lines, ""))
	got, all, err = LinesSinceHead(context.Background(), root, path, 5*time.Second)
	wantLines(t, got, all, err, set(4))
}

func TestUnchangedTrackedFileHasNoLines(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(3)})
	got, all, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/a.ex"), 5*time.Second)
	wantLines(t, got, all, err, set())
}

func TestUntrackedFileIsWholeFile(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(3)})
	write(t, filepath.Join(root, "lib/new.ex"), numbered(3))
	got, all, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/new.ex"), 5*time.Second)
	wantAll(t, got, all, err)
}

func TestNoHeadCommitIsWholeFile(t *testing.T) {
	root := repo(t, nil)
	write(t, filepath.Join(root, "a.ex"), numbered(3))
	gitIn(t, root, "add", "a.ex") // tracked, but there is no HEAD to diff against
	got, all, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "a.ex"), 5*time.Second)
	wantAll(t, got, all, err)
}

func TestPathspecCharactersAreLiteral(t *testing.T) {
	root := repo(t, map[string]string{"lib/[ab].ex": numbered(3), "lib/a.ex": numbered(3)})
	write(t, filepath.Join(root, "lib/a.ex"), "changed\n"+numbered(3))
	write(t, filepath.Join(root, "lib/[ab].ex"), numbered(3)+"added\n")
	// as a glob, "[ab].ex" would name lib/a.ex and report its line 1 too
	got, all, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/[ab].ex"), 5*time.Second)
	wantLines(t, got, all, err, set(4))
}

// A git that fails says nothing about the lines: that is an error, never "the whole file".
func TestGitFailureIsAnError(t *testing.T) {
	for name, rules := range map[string][]fakegit.Rule{
		"ls-files":                       {{Sub: "ls-files", Exit: 128}},
		"diff":                           {{Sub: "diff", Exit: 128}},
		"diff and the question for HEAD": {{Sub: "diff", Exit: 128}, {Sub: "rev-parse", Exit: 128}},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{"lib/a.ex": numbered(3)})
			write(t, filepath.Join(root, "lib/a.ex"), "changed\n")
			fakegit.Install(t, rules...)
			got, all, err := LinesSinceHead(context.Background(), filepath.Join(root, "lib"), filepath.Join(root, "lib/a.ex"), 5*time.Second)
			wantGitError(t, got, all, err)
		})
	}
}

func TestGitMissingInARepositoryIsAnError(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(3)})
	t.Setenv("PATH", t.TempDir())
	got, all, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/a.ex"), 5*time.Second)
	wantGitError(t, got, all, err)
}

// A project that is in no repository has no HEAD to compare with: every line counts, with git or without.
func TestNoRepositoryIsWholeFile(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.ex"), numbered(3))
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	got, all, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "a.ex"), 5*time.Second)
	wantAll(t, got, all, err)
	t.Setenv("PATH", t.TempDir())
	got, all, err = LinesSinceHead(context.Background(), root, filepath.Join(root, "a.ex"), 5*time.Second)
	wantAll(t, got, all, err)
}

// A folder reached through a link lies in the repository of its target.
func TestGitFailureBehindALinkIsAnError(t *testing.T) {
	root := repo(t, map[string]string{"sub/a.go": numbered(3)})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(root, "sub"), link); err != nil {
		t.Skip("no symbolic links here")
	}
	write(t, filepath.Join(root, ".git", "index"), "no index")
	got, all, err := LinesSinceHead(t.Context(), link, filepath.Join(link, "a.go"), 5*time.Second)
	wantGitError(t, got, all, err)
	if err == nil || !strings.HasPrefix(err.Error(), "git failed: ") {
		t.Errorf("LinesSinceHead error = %v, want git's own message in it", err)
	}
}

func wantGitError(t *testing.T, got map[int]bool, all bool, err error) {
	t.Helper()
	if !errors.Is(err, ErrGit) || all || got != nil {
		t.Errorf("got %v all=%v err=%v, want ErrGit alone", got, all, err)
	}
	if err != nil && (!strings.HasPrefix(err.Error(), "git failed") || errkind.Of(err) != errkind.Other) {
		t.Errorf("err %q of kind %q, want \"git failed\" and kind other", err, errkind.Of(err))
	}
}

func TestGitTimeoutRaisesLookupError(t *testing.T) {
	for _, step := range []string{"ls-files", "diff"} {
		root := repo(t, map[string]string{"lib/a.ex": numbered(3)})
		write(t, filepath.Join(root, "lib/a.ex"), "changed\n")
		fakegit.Install(t, fakegit.Rule{Sub: step, Sleep: 30 * time.Second})
		start := time.Now() // TIME-01: test measures how long the timeout took on the wall clock
		_, _, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/a.ex"), 500*time.Millisecond)
		if !errors.Is(err, ErrTimeout) {
			t.Errorf("%s: err %v, want ErrTimeout", step, err)
		}
		if time.Since(start) > 5*time.Second { // TIME-01: same
			t.Errorf("%s: the timeout took %v", step, time.Since(start)) // TIME-01: same
		}
	}
}

// TestCallerCancelIsTimeout: a caller that cancels its context mid-call takes the timeout branch
// (ErrTimeout, the git cut off), the same as the lookup's own deadline.
func TestCallerCancelIsTimeout(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(3)})
	write(t, filepath.Join(root, "lib/a.ex"), "changed\n")
	fakegit.Install(t, fakegit.Rule{Sub: "diff", Sleep: 30 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	timer := time.AfterFunc(300*time.Millisecond, cancel)
	defer timer.Stop()
	start := time.Now() // TIME-01: test measures how long the cut-off took on the wall clock
	_, _, err := LinesSinceHead(ctx, root, filepath.Join(root, "lib/a.ex"), 20*time.Second)
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("err %v, want ErrTimeout", err)
	}
	if d := time.Since(start); d > 10*time.Second { // TIME-01: same
		t.Errorf("the cancelled lookup took %v", d)
	}
	if _, _, err := LinesSinceHead(ctx, root, filepath.Join(root, "lib/a.ex"), 20*time.Second); !errors.Is(err, ErrTimeout) {
		t.Errorf("an already cancelled ctx: err %v, want ErrTimeout", err)
	}
}

func TestOneDeadlineForBothGitCalls(t *testing.T) {
	// each call alone fits in 0.5 s, both together do not (OQ 61: one deadline, not one each)
	root := repo(t, map[string]string{"lib/a.ex": numbered(3)})
	write(t, filepath.Join(root, "lib/a.ex"), "changed\n")
	fakegit.Install(t, fakegit.Rule{Sub: "ls-files", Sleep: 300 * time.Millisecond}, fakegit.Rule{Sub: "diff", Sleep: 300 * time.Millisecond})
	_, _, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/a.ex"), 500*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("err %v, want ErrTimeout", err)
	}
}

func TestNoTimeLeftStartsNoGit(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(3)})
	calls := filepath.Join(t.TempDir(), "calls")
	fakegit.Install(t, fakegit.Rule{Sub: "*", Log: calls})
	_, _, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/a.ex"), 0)
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("err %v, want ErrTimeout", err)
	}
	if _, statErr := os.Stat(calls); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("git was started: %v", statErr)
	}
}

func TestUserDiffConfigCannotChangeHunks(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(5)})
	write(t, filepath.Join(root, "lib/a.ex"), strings.Replace(numbered(5), "line 2", "new 2", 1))
	junk := filepath.Join(t.TempDir(), "junk-diff")
	write(t, junk, "#!/bin/sh\necho '@@ -1 +40,3 @@'\n")
	if err := os.Chmod(junk, 0o755); err != nil {
		t.Fatal(err)
	}
	config := [][2]string{{"color.ui", "always"}, {"color.diff", "always"}, {"diff.external", junk}}
	t.Setenv("GIT_CONFIG_COUNT", fmt.Sprint(len(config)))
	for i, kv := range config {
		t.Setenv(fmt.Sprintf("GIT_CONFIG_KEY_%d", i), kv[0])
		t.Setenv(fmt.Sprintf("GIT_CONFIG_VALUE_%d", i), kv[1])
	}
	got, all, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/a.ex"), 5*time.Second)
	wantLines(t, got, all, err, set(2))
}

// TestHunkHeaderInsideALineDoesNotCount: only "\n" ends a line of the diff, so text shaped like a
// hunk header after a lone "\r" is content.
func TestHunkHeaderInsideALineDoesNotCount(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": "one\n"})
	write(t, filepath.Join(root, "lib/a.ex"), "one\nx\r@@ -1 +9,2 @@\n")
	got, all, err := LinesSinceHead(context.Background(), root, filepath.Join(root, "lib/a.ex"), 5*time.Second)
	wantLines(t, got, all, err, set(2))
}

// changed_lines: one call for both kinds of edit

func TestChangedLinesUsesNewTextsThenHead(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(5)})
	path := filepath.Join(root, "lib/a.ex")
	write(t, path, strings.Replace(numbered(5), "line 4", "new 4", 1))
	got, all, err := new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: path, NewTexts: []string{"new 4"}}, 5*time.Second)
	wantLines(t, got, all, err, set(4))
	got, all, err = new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: path, ByDiff: true}, 5*time.Second)
	wantLines(t, got, all, err, set(4))
	got, all, err = new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: path, NewTexts: []string{"gone"}}, 5*time.Second)
	wantLines(t, got, all, err, set(4)) // reformatted after the edit
	got, all, err = new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: path, NewTexts: []string{"line 3\nnew 4\nline 5"}}, 5*time.Second)
	wantLines(t, got, all, err, set(4)) // the edit repeats the lines around it
	got, all, err = new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: path, NewTexts: []string{"line"}}, 5*time.Second)
	wantLines(t, got, all, err, set()) // it stands elsewhere, where nothing changed
}

func TestChangedLinesTranslatesNewlines(t *testing.T) {
	// "\r\n" and "\r" become "\n" before the new texts are searched
	root := repo(t, nil)
	path := filepath.Join(root, "crlf.ex")
	write(t, path, "a\r\nb\rc\nd\n")
	got, all, err := new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: path, NewTexts: []string{"c\nd"}}, 5*time.Second)
	wantLines(t, got, all, err, set(3, 4))
}

func TestChangedLinesUnreadableFileRaisesLookupError(t *testing.T) {
	root := repo(t, nil)
	_, _, err := new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: filepath.Join(root, "missing.ex"), NewTexts: []string{"x"}}, 5*time.Second)
	var lookup *LookupError
	if !errors.As(err, &lookup) || lookup.Detail != "not_found" {
		t.Errorf("missing file: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "dir.ex"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err = new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: filepath.Join(root, "dir.ex"), NewTexts: []string{"x"}}, 5*time.Second)
	if !errors.As(err, &lookup) || lookup.Detail != "not_regular" {
		t.Errorf("a folder: %v", err)
	}
	write(t, filepath.Join(root, "big.ex"), strings.Repeat("x", MaxTextBytes+1))
	_, _, err = new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: filepath.Join(root, "big.ex"), NewTexts: []string{"x"}}, 5*time.Second)
	if !errors.As(err, &lookup) || lookup.Detail != "too_large" {
		t.Errorf("a file over the cap: %v", err)
	}
	write(t, filepath.Join(root, "bad.ex"), "\xff\xfe\n")
	_, _, err = new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: filepath.Join(root, "bad.ex"), NewTexts: []string{"x"}}, 5*time.Second)
	if !errors.As(err, &lookup) || lookup.Detail != "decode" {
		t.Errorf("non-UTF-8 file: %v", err)
	}
	if errors.Is(err, ErrTimeout) {
		t.Error("a read error is not a timeout")
	}
}

func TestLookupErrorKinds(t *testing.T) {
	root := repo(t, nil)
	if err := os.Mkdir(filepath.Join(root, "dir.ex"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "big.ex"), strings.Repeat("x", MaxTextBytes+1))
	write(t, filepath.Join(root, "bad.ex"), "\xff\xfe\n")
	for name, want := range map[string]errkind.Kind{
		"missing.ex": errkind.NotFound, "dir.ex": errkind.NotRegular, "big.ex": errkind.TooLarge, "bad.ex": errkind.Decode,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := new(Lookup).ChangedLines(context.Background(), root, model.EditedFile{Path: filepath.Join(root, name), NewTexts: []string{"x"}}, 5*time.Second)
			if got := errkind.Of(err); got != want {
				t.Errorf("%s: %s, want %s", name, got, want)
			}
		})
	}
	if got := errkind.Of(&LookupError{Detail: "x"}); got != errkind.IO {
		t.Errorf("no kind set: %s", got)
	}
	if got := errkind.Of(ErrTimeout); got != errkind.Timeout {
		t.Errorf("ErrTimeout: %s", got)
	}
}

func TestSecondFakegitInstallReachesTheRealGit(t *testing.T) {
	// the second shim must run the real git, not the first shim (which would run itself without end)
	fakegit.Install(t, fakegit.Rule{Sub: "diff", Sleep: time.Second})
	fakegit.Install(t, fakegit.Rule{Sub: "diff", Sleep: time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "git", "--version").CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "git version") {
		t.Fatalf("git --version through two shims: %v %q", err, out)
	}
}

// TestLinesFromNewTextsIsLinear: a new text that occurs on every line of a large file is counted in
// linear time; the result is every line.
func TestLinesFromNewTextsIsLinear(t *testing.T) {
	const n = 400_000
	text := strings.Repeat("\n", n)
	start := time.Now()
	lines, all := LinesFromNewTexts(text, []string{"\n", "\n\n\n"})
	if d := time.Since(start); d > 10*time.Second { // a loose bound: the result is the pin
		t.Fatalf("took %v", d)
	}
	if all || len(lines) != n+1 || !lines[1] || !lines[n+1] {
		t.Fatalf("all %v, %d lines", all, len(lines))
	}
	got, _ := LinesFromNewTexts("a\nb\nab\nb", []string{"b\na", "b"})
	if want := set(2, 3, 4); !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A ctx without a deadline has no wall-clock pre-check: git runs, bounded by ctx alone (a
// regression once: the zero deadline of such a ctx read as "no time left", so the call never started). A ctx
// whose deadline has passed, or one cancelled, is still ErrTimeout without a call.
func TestGitWithoutADeadlineRuns(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	root := t.TempDir()
	gitIn(t, root, "init", "-q")
	out, _, code, err := git(context.Background(), root, []string{"rev-parse", "--is-inside-work-tree"})
	if err != nil || code != 0 || strings.TrimSpace(string(out)) != "true" {
		t.Fatalf("no deadline: out %q, code %d, err %v", out, code, err)
	}
	past, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, _, _, err := git(past, root, []string{"rev-parse"}); !errors.Is(err, ErrTimeout) {
		t.Errorf("a passed deadline: err %v, want ErrTimeout", err)
	}
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if _, _, _, err := git(cancelled, root, []string{"rev-parse"}); !errors.Is(err, ErrTimeout) {
		t.Errorf("a cancelled ctx: err %v, want ErrTimeout", err)
	}
}

// TestAnEditedPathBelowAFileIsIO runs on every OS: an edited path below a file is of kind io, as
// Linux answers (ENOTDIR), never not_found (Windows says ERROR_PATH_NOT_FOUND, which Go counts as
// not-exist).
func TestAnEditedPathBelowAFileIsIO(t *testing.T) {
	root := repo(t, nil)
	write(t, filepath.Join(root, "f.ex"), "x\n")
	path := filepath.Join(root, "f.ex", "x.ex")
	_, _, err := new(Lookup).ChangedLines(t.Context(), root, model.EditedFile{Path: path, NewTexts: []string{"x"}}, 5*time.Second)
	var lookup *LookupError
	if !errors.As(err, &lookup) || lookup.Detail != "io" || errkind.Of(err) != errkind.IO {
		t.Errorf("ChangedLines(%q) = %v (kind %q), want a LookupError of kind io", path, err, errkind.Of(err))
	}
}

// A file that moved is compared with what it was in the HEAD commit: its old lines are not changed.
func TestLinesSinceHeadOfAMovedFile(t *testing.T) {
	const from, to = "lib/a.ex", "app/lib/ü b.ex"
	moved := func(t *testing.T) (root, path string) {
		root = repo(t, map[string]string{from: numbered(20), "app/other.ex": "other\n"})
		path = filepath.Join(root, to)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		gitIn(t, root, "mv", from, to)
		return root, path
	}
	since := func(root, path string) (map[int]bool, bool, error) {
		return LinesSinceHead(context.Background(), root, path, 5*time.Second)
	}
	t.Run("nothing else", func(t *testing.T) {
		root, path := moved(t)
		got, all, err := since(root, path)
		wantLines(t, got, all, err, set())
	})
	t.Run("and edited, staged or not", func(t *testing.T) {
		root, path := moved(t)
		text := strings.Replace(numbered(20), "line 3\n", "staged\n", 1)
		write(t, path, text)
		gitIn(t, root, "add", "-A")
		write(t, path, text+"unstaged\n")
		got, all, err := since(root, path)
		wantLines(t, got, all, err, set(3, 21))
	})
	t.Run("seen from a subfolder, with the user's settings", func(t *testing.T) {
		root, path := moved(t)
		for _, kv := range [][2]string{{"diff.renames", "false"}, {"diff.relative", "true"}, {"diff.noprefix", "true"}, {"core.abbrev", "5"}} {
			gitIn(t, root, "config", kv[0], kv[1])
		}
		got, all, err := since(filepath.Join(root, "app"), path)
		wantLines(t, got, all, err, set())
	})
	t.Run("a new file beside a deleted one", func(t *testing.T) {
		root := repo(t, map[string]string{from: numbered(20)})
		path := filepath.Join(root, "lib/new.ex")
		write(t, path, "one\ntwo\n")
		gitIn(t, root, "rm", "-q", from)
		gitIn(t, root, "add", "-A")
		got, all, err := since(root, path)
		wantLines(t, got, all, err, set(1, 2))
	})
	t.Run("git cannot tell what moved", func(t *testing.T) {
		root, path := moved(t)
		fakegit.Install(t, fakegit.Rule{Sub: "--raw", Exit: 128})
		got, all, err := since(root, path)
		if err != nil || all || len(got) != 20 {
			t.Errorf("got %v all=%v err=%v, want the 20 lines of a new file", got, all, err)
		}
	})
}

// What moved is asked once per repository, however many files are new and from whichever folder.
func TestLookupAsksOnceWhatMoved(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(20), "lib/b.ex": numbered(30), "app/other.ex": "other\n"})
	gitIn(t, root, "mv", "lib/a.ex", "app/a.ex")
	gitIn(t, root, "mv", "lib/b.ex", "app/b.ex")
	write(t, filepath.Join(root, "app/new.ex"), "one\n")
	gitIn(t, root, "add", "-A")
	calls := filepath.Join(t.TempDir(), "calls")
	fakegit.Install(t, fakegit.Rule{Sub: "--raw", Log: calls})
	lookup := Lookup{limit: time.Minute}
	for _, tc := range []struct {
		from, file string
		want       map[int]bool
	}{{"", "app/a.ex", set()}, {"app", "app/b.ex", set()}, {"lib", "app/new.ex", set(1)}} {
		from := filepath.Join(root, tc.from)
		if err := os.MkdirAll(from, 0o755); err != nil {
			t.Fatal(err)
		}
		got, all, err := lookup.LinesSinceHead(t.Context(), from, filepath.Join(root, tc.file), time.Minute)
		wantLines(t, got, all, err, tc.want)
	}
	if n := callsIn(t, calls); n != 1 {
		t.Errorf("git was asked %d times what moved, want once", n)
	}
	lookup.Forget()
	gitIn(t, root, "mv", "app/a.ex", "app/later.ex")
	got, all, err := lookup.LinesSinceHead(t.Context(), root, filepath.Join(root, "app/later.ex"), time.Minute)
	wantLines(t, got, all, err, set())
	if n := callsIn(t, calls); n != 2 {
		t.Errorf("git was asked %d times what moved with a Forget between, want twice", n)
	}
}

// A repository too large to find what moved in time costs that time once, and its new files count as new.
func TestLookupWithoutTimeForWhatMoved(t *testing.T) {
	root := repo(t, map[string]string{"lib/a.ex": numbered(20), "lib/b.ex": numbered(20)})
	other := repo(t, map[string]string{"c.ex": numbered(20)})
	gitIn(t, root, "mv", "lib/a.ex", "a.ex")
	gitIn(t, root, "mv", "lib/b.ex", "b.ex")
	gitIn(t, other, "mv", "c.ex", "d.ex")
	calls := filepath.Join(t.TempDir(), "calls")
	fakegit.Install(t, fakegit.Rule{Sub: "--raw", Sleep: 30 * time.Second, Log: calls})
	// The limit must leave the fake git time to log its call, which takes long on a busy Windows.
	lookup := Lookup{limit: 2 * time.Second}
	start := time.Now() // TIME-01: test measures how long the lookups took on the wall clock
	for _, file := range [][2]string{{root, "a.ex"}, {root, "b.ex"}, {other, "d.ex"}} {
		got, all, err := lookup.LinesSinceHead(t.Context(), file[0], filepath.Join(file[0], file[1]), time.Minute)
		if err != nil || all || len(got) != 20 {
			t.Errorf("%s: got %v all=%v err=%v, want the 20 lines of a new file", file[1], got, all, err)
		}
		lookup.Forget() // it gives no new time
	}
	if d := time.Since(start); d > 25*time.Second { // TIME-01: same
		t.Errorf("the lookups took %v", d)
	}
	if n := callsIn(t, calls); n != 1 {
		t.Errorf("git was asked %d times what moved, want once", n)
	}
}

func callsIn(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

// The attribute that hides a file's diff from people does not hide its changed lines.
func TestLinesSinceHeadOfAFileWithoutDiff(t *testing.T) {
	root := repo(t, map[string]string{".gitattributes": "*.ex -diff\n", "lib/a.ex": numbered(5), "lib/b.ex": numbered(20)})
	write(t, filepath.Join(root, "lib/a.ex"), numbered(5)+"added\n")
	gitIn(t, root, "mv", "lib/b.ex", "lib/c.ex")
	write(t, filepath.Join(root, "lib/c.ex"), numbered(20)+"added\n")
	for file, want := range map[string]map[int]bool{"lib/a.ex": set(6), "lib/c.ex": set(21)} {
		got, all, err := LinesSinceHead(t.Context(), root, filepath.Join(root, file), 5*time.Second)
		wantLines(t, got, all, err, want)
	}
}

// Settings of the user that widen a hunk or change what a line is do not change the lines.
func TestUserSettingsCannotWidenHunks(t *testing.T) {
	root := repo(t, map[string]string{"a.ex": numbered(20), ".gitattributes": "*.ex diff=double\n"})
	gitIn(t, root, "config", "diff.interHunkContext", "20")
	gitIn(t, root, "config", "diff.double.textconv", "sed p")
	t.Setenv("GIT_DIFF_OPTS", "-u20")
	path := filepath.Join(root, "a.ex")
	write(t, path, strings.NewReplacer("line 3\n", "three\n", "line 9\n", "nine\n").Replace(numbered(20)))
	lines, all, err := LinesSinceHead(t.Context(), root, path, 10*time.Second)
	wantLines(t, lines, all, err, set(3, 9))
}

// While a merge or a cherry-pick is concluded, what the other commit brings is not changed here.
func TestLinesOfTheOtherCommitAreNotChanged(t *testing.T) {
	for _, command := range []string{"merge", "cherry-pick"} {
		t.Run(command, func(t *testing.T) {
			root := repo(t, map[string]string{"a.ex": numbered(9), "both.ex": numbered(9)})
			gitIn(t, root, "checkout", "-q", "-b", "other")
			write(t, filepath.Join(root, "a.ex"), strings.Replace(numbered(9), "line 2\n", "theirs\n", 1))
			write(t, filepath.Join(root, "new.ex"), numbered(3))
			write(t, filepath.Join(root, "both.ex"), strings.Replace(numbered(9), "line 5\n", "theirs\n", 1))
			gitIn(t, root, "add", "-A")
			gitIn(t, root, "commit", "-qm", "other")
			gitIn(t, root, "checkout", "-q", "-")
			write(t, filepath.Join(root, "both.ex"), strings.Replace(numbered(9), "line 5\n", "ours\n", 1))
			gitIn(t, root, "commit", "-qam", "ours")
			gitConflict(t, root, command, "other")
			write(t, filepath.Join(root, "both.ex"), strings.Replace(numbered(9), "line 5\n", "ours\ntheirs\nresolved\n", 1))
			write(t, filepath.Join(root, "new.ex"), "first\n"+numbered(3))
			for name, want := range map[string]map[int]bool{"a.ex": set(), "both.ex": set(7), "new.ex": set(1)} {
				lines, all, err := LinesSinceHead(t.Context(), root, filepath.Join(root, name), 10*time.Second)
				if err != nil || all || !equalSet(lines, want) {
					t.Errorf("%s: lines %v, all %v, %v; want %v", name, lines, all, err, want)
				}
			}
			gitIn(t, root, "add", "-A") // the same once the conflict is marked as resolved
			lines, all, err := LinesSinceHead(t.Context(), root, filepath.Join(root, "both.ex"), 10*time.Second)
			wantLines(t, lines, all, err, set(7))
		})
	}
}

// A file moved without Git is compared with the one that is gone, before anybody adds it.
func TestLinesSinceHeadOfAFileMovedWithoutGit(t *testing.T) {
	root := repo(t, map[string]string{"pkg/a.ex": numbered(9), "pkg/b.ex": "x\ny\n", "pkg/c.exs": numbered(9)})
	move := func(from, to, text string) string {
		t.Helper()
		if err := os.Remove(filepath.Join(root, from)); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(root, to), text)
		return filepath.Join(root, to)
	}
	copied := filepath.Join(root, "pkg/copy.ex")
	write(t, copied, numbered(9))
	lines, all, err := LinesSinceHead(t.Context(), root, copied, 10*time.Second)
	wantAll(t, lines, all, err)               // nothing is gone: a new file
	if err := os.Remove(copied); err != nil { // else Git takes it for what became of a.ex
		t.Fatal(err)
	}
	other := move("pkg/a.ex", "lib/other.ex", strings.Replace(numbered(9), "line 4\n", "four\nline 1\n", 1))
	lines, all, err = LinesSinceHead(t.Context(), root, other, 10*time.Second)
	wantLines(t, lines, all, err, set(4, 5))
	lines, all, err = LinesSinceHead(t.Context(), root, move("pkg/b.ex", "pkg/else.ex", "one\ntwo\nthree\n"), 10*time.Second)
	wantAll(t, lines, all, err) // not like the one that is gone
}

// A line that only changed its place in a file moved without Git is an added one, as in any other file.
func TestLinesSinceHeadOfALineMovedInAMovedFile(t *testing.T) {
	root := repo(t, map[string]string{"old.ex": numbered(20)})
	if err := os.Remove(filepath.Join(root, "old.ex")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "fresh.ex")
	write(t, path, strings.NewReplacer("line 3\n", "", "line 15\n", "line 15\nline 3\n").Replace(numbered(20)))
	lines, all, err := LinesSinceHead(t.Context(), root, path, 10*time.Second)
	wantLines(t, lines, all, err, set(15))
}

// A folder moved without Git: each file is found at the cost of one question, and nothing of the
// repository is written.
func TestLinesSinceHeadOfAMovedFolder(t *testing.T) {
	files := map[string]string{"keep.ex": "keep\n", "gone.ex": "gone\n"}
	for i := range 100 {
		files[fmt.Sprintf("old/f%d.ex", i)] = fmt.Sprintf("file %d\n", i) + numbered(20)
	}
	root := repo(t, files)
	state := func() string {
		t.Helper()
		index, err := os.ReadFile(filepath.Join(root, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		objects, err := exec.Command("git", "-C", root, "count-objects", "-v").Output()
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%x\n%s", sha256.Sum256(index), objects)
	}
	before := state()
	if err := os.Mkdir(filepath.Join(root, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "old"), filepath.Join(root, "lib", "new")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q", "lib/nested.ex") // a repository inside is not this one's
	write(t, filepath.Join(root, "lib/new/f7.ex"), "file 7\n"+numbered(20)+"added\n")
	calls := filepath.Join(t.TempDir(), "calls")
	fakegit.Install(t, fakegit.Rule{Sub: "--raw", Log: calls})
	lookup := Lookup{limit: time.Minute}
	for i := range 100 {
		want := set()
		if i == 7 {
			want = set(22)
		}
		lines, all, err := lookup.LinesSinceHead(t.Context(), root, filepath.Join(root, "lib", "new", fmt.Sprintf("f%d.ex", i)), time.Minute)
		if err != nil || all || !equalSet(lines, want) {
			t.Errorf("f%d.ex: lines %v, all %v, %v; want %v", i, lines, all, err, want)
		}
	}
	if n := callsIn(t, calls); n > 2 {
		t.Errorf("git was asked %d times what moved, want at most twice", n)
	}
	if after := state(); after != before {
		t.Errorf("the repository changed: %s, before: %s", after, before)
	}
}

// What the other commit brings into a file that this side renamed is not changed here either.
func TestLinesOfTheOtherCommitInARenamedFile(t *testing.T) {
	root := repo(t, map[string]string{"a.ex": numbered(20), "both.ex": numbered(9)})
	gitIn(t, root, "checkout", "-q", "-b", "other")
	write(t, filepath.Join(root, "a.ex"), strings.Replace(numbered(20), "line 2\n", "theirs\n", 1))
	write(t, filepath.Join(root, "both.ex"), strings.Replace(numbered(9), "line 5\n", "theirs\n", 1))
	gitIn(t, root, "commit", "-qam", "other")
	gitIn(t, root, "checkout", "-q", "-")
	gitIn(t, root, "mv", "a.ex", "b.ex")
	write(t, filepath.Join(root, "both.ex"), strings.Replace(numbered(9), "line 5\n", "ours\n", 1))
	gitIn(t, root, "commit", "-qam", "ours")
	gitConflict(t, root, "merge", "other")
	path := filepath.Join(root, "b.ex")
	lines, all, err := LinesSinceHead(t.Context(), root, path, 10*time.Second)
	wantLines(t, lines, all, err, set())
	write(t, path, strings.NewReplacer("line 2\n", "theirs\n", "line 9\n", "nine\n").Replace(numbered(20)))
	lines, all, err = LinesSinceHead(t.Context(), root, path, 10*time.Second)
	wantLines(t, lines, all, err, set(9))
}
