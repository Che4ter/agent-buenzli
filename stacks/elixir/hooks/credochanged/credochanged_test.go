package credochanged

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/proctree/proctreetest"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixrun"
)

func needSh(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake mix and mise are sh scripts")
	}
}

func script(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// sandbox is a Mix project with lib/a.ex, a bin folder for fake tools and a PATH of only sh, touch
// and sleep (a host Mise must not be found).
type sandbox struct {
	t                      *testing.T
	root, target, ran, bin string
	check                  checkrun.Check // the binary's, unless a test replaces something
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	needSh(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &sandbox{t: t, root: filepath.Join(base, "p"), bin: filepath.Join(base, "p", "bin")}
	s.check = check(runCredo, listCredo)
	s.target = filepath.Join(s.root, "lib", "a.ex")
	s.ran = filepath.Join(s.root, "mix-ran")
	for _, d := range []string{filepath.Join(s.root, "lib"), s.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sys := filepath.Join(base, "sysbin")
	if err := os.MkdirAll(sys, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"sh", "touch", "sleep", "git"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(p, filepath.Join(sys, tool)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.root, "mix.exs"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.target, []byte("defmodule Fixture do\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", s.bin+string(os.PathListSeparator)+sys)
	t.Setenv("BUENZLI_CREDO_LOG", filepath.Join(s.root, "hook.log"))
	t.Setenv("BUENZLI_CREDO_LOG_STDERR", "")
	t.Setenv("BUENZLI_CREDO_BUDGET", "60")
	s.mix("echo '{\"issues\":[]}'")
	return s
}

func (s *sandbox) mix(body string) {
	if err := os.WriteFile(filepath.Join(s.bin, "mix"), []byte("#!/bin/sh\ntouch '"+s.ran+"'\n"+body+"\n"), 0o755); err != nil {
		panic(err)
	}
}

func (s *sandbox) logEntries(t *testing.T) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.root, "hook.log"))
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func (s *sandbox) ranMix() bool { _, err := os.Stat(s.ran); return err == nil }

// whole is an edit checked as a whole file (a new text the file does not hold).
func whole(path string) model.EditedFile {
	return model.EditedFile{Path: path, NewTexts: []string{"\x00"}}
}

// handle is the hook on the edits, seen from the project.
func (s *sandbox) handle(edits ...model.EditedFile) model.Decision {
	s.t.Helper()
	return s.handleIn(s.t.Context(), model.HookEnv{}, edits...)
}

func (s *sandbox) handleIn(ctx context.Context, env model.HookEnv, edits ...model.EditedFile) model.Decision {
	s.t.Helper()
	ev := model.Event{Kind: model.PostEdit, Cwd: s.root, Root: s.root, SessionID: "s1", Edits: edits}
	d, err := s.check.Edits()(ctx, ev, env)
	if err != nil {
		s.t.Fatalf("handler error: %v", err)
	}
	return d
}

// told is the decision with the lines as one advisory message.
func told(lines ...string) model.Decision {
	return model.Decision{Context: []string{strings.Join(lines, "\n")}}
}

func (s *sandbox) want(what string, got, want model.Decision) {
	s.t.Helper()
	if diff := cmp.Diff(want, got); diff != "" {
		s.t.Errorf("the hook on %s (-want +got):\n%s", what, diff)
	}
}

// credo replaces the run of Credo; which files the project's own run reads is not known.
func (s *sandbox) credo(run credoRunner) {
	s.check = check(run, func(context.Context, string, time.Duration, mixrun.Command) ([]string, error) { return nil, nil })
}

// queue is the queue file of the project.
func (s *sandbox) queue() string { return filepath.Join(s.root, "_build", ".credo-hook.pending") }

// write writes a file of the project and returns its path.
func (s *sandbox) write(name, text string) string {
	s.t.Helper()
	path := filepath.Join(s.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		s.t.Fatal(err)
	}
	return path
}

// found is an issue of a check of the package.
func found(check string, line int, message string) issue {
	return issue{Line: line, Check: "Buenzli.Credo." + check, Message: message}
}

// report is a mix script body that prints a Credo report of the issues.
func report(issues ...issue) string {
	if issues == nil {
		issues = []issue{}
	}
	b, err := json.Marshal(map[string]any{"issues": issues})
	if err != nil {
		panic(err)
	}
	return "echo '" + string(b) + "'"
}

// TestIssuesOnTheEditedLines: an issue is told on the lines of the edit, with its check; one of the
// file, without a line, only when every line counts.
func TestIssuesOnTheEditedLines(t *testing.T) {
	s := newSandbox(t)
	s.mix(report(found("Other", 1, "first"), found("Other", 2, "second"), found("Other", 0, "of the file")))
	s.want("one line", s.handle(model.EditedFile{Path: s.target, NewTexts: []string{"end"}}),
		told(s.check.Header, "- lib/a.ex:2: second (Other)"))
	s.want("the whole file", s.handle(whole(s.target)),
		told(s.check.Header, "- lib/a.ex:1: first (Other)", "- lib/a.ex:2: second (Other)", "- lib/a.ex: of the file (Other)"))
}

// The checks whose issues block, listed here again so that a check dropped from the set fails.
func TestEveryBlockingCheckBlocks(t *testing.T) {
	for _, tc := range []struct {
		check string
		want  bool
	}{
		{"NoSystemClock", true}, {"NoRawErrorInLogger", true}, {"CatchAllElse", true},
		{"UnboundedIdParse", false}, {"NoCatchAllWithElse", false}, {"Other", false},
	} {
		t.Run(tc.check, func(t *testing.T) {
			s := newSandbox(t)
			s.mix(report(found(tc.check, 1, "m")))
			line := "- lib/a.ex:1: m (" + tc.check + ")"
			want := told(s.check.Header, line)
			if tc.want {
				want = model.Decision{Block: []string{s.check.BlockHeader + "\n" + line}}
			}
			s.want(tc.check, s.handle(whole(s.target)), want)
		})
	}
}

// TestNotCheckedIsToldOncePerReason: each way a file goes unchecked is one line, told once per agent
// of a session; the next file of the project with the same reason is not news.
func TestNotCheckedIsToldOncePerReason(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		setup        func(t *testing.T, s *sandbox)
	}{
		{"failed run", "it failed", func(_ *testing.T, s *sandbox) { s.mix("exit 1") }},
		{"cannot start", "it failed", func(_ *testing.T, s *sandbox) {
			s.credo(func(context.Context, string, string, time.Duration, mixrun.Command) ([]issue, error) {
				return nil, os.ErrPermission
			})
		}},
		{"no report", "it gave no report", func(_ *testing.T, s *sandbox) { s.mix("echo hello") }},
		{"dependencies", "dependencies missing, run mix deps.get", func(_ *testing.T, s *sandbox) { s.mix(depsFailure) }},
		{"mise", "mise cannot resolve mix", func(t *testing.T, s *sandbox) {
			script(t, filepath.Join(s.bin, "mise"), managed+"[ \"$1\" = which ] && exit 1\nexit 0")
		}},
		{"budget", "BUENZLI_CREDO_BUDGET is no number of seconds", func(t *testing.T, _ *sandbox) {
			t.Setenv("BUENZLI_CREDO_BUDGET", "a minute")
		}},
		{"_build a file", "lock unusable", func(_ *testing.T, s *sandbox) { s.write("_build", "") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			tc.setup(t, s)
			env := model.HookEnv{DataDir: t.TempDir()}
			b := s.write("lib/b.ex", "x\n")
			s.want("two files", s.handleIn(t.Context(), env, whole(s.target), whole(b)),
				told("Not checked by Credo ("+tc.reason+"): lib/a.ex, lib/b.ex"))
			s.want("the second edit", s.handleIn(t.Context(), env, whole(s.target)), model.Decision{})
		})
	}
}

// TestNoRunForTheProjectKeepsTheQueue: what stops the check of every file is found out once, and a
// file from the queue waits for a run that can check it.
func TestNoRunForTheProjectKeepsTheQueue(t *testing.T) {
	s := newSandbox(t)
	runs := 0
	s.credo(func(context.Context, string, string, time.Duration, mixrun.Command) ([]issue, error) {
		runs++
		return nil, &failedRun{reason: whyDeps, code: 1}
	})
	b := s.write("lib/b.ex", "x\n")
	s.enqueue(b)
	s.handle(whole(s.target))
	if got := s.queued(); runs != 1 || !slices.Equal(got, []string{b}) {
		t.Errorf("Credo ran %d times, the queue holds %v; want one run, and %s", runs, got, b)
	}
}

// TestAFileWithItsRunLeavesTheQueue: a file from the queue whose own run took too long is told, and
// does not take the time of the next run as well; the one that the time did not suffice for waits.
func TestAFileWithItsRunLeavesTheQueue(t *testing.T) {
	s := newSandbox(t)
	b, c := s.write("lib/b.ex", "x\n"), s.write("lib/c.ex", "x\n")
	s.enqueue(b, c)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.credo(func(_ context.Context, _, rel string, _ time.Duration, _ mixrun.Command) ([]issue, error) {
		if rel == filepath.Join("lib", "b.ex") {
			cancel()
			return nil, errTimeout
		}
		return nil, nil
	})
	s.want("a queue", s.handleIn(ctx, model.HookEnv{}, whole(s.target)), told("Not checked by Credo (time): lib/b.ex"))
	if got := s.queued(); !slices.Equal(got, []string{c}) {
		t.Errorf("the queue holds %v, want %s", got, c)
	}
}

// enqueue leaves the files in the queue of the project, as a run that found the lock busy does.
func (s *sandbox) enqueue(paths ...string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.queue()), 0o755); err != nil {
		s.t.Fatal(err)
	}
	for _, p := range paths {
		if err := projlock.Enqueue(s.t.Context(), s.queue(), p); err != nil {
			s.t.Fatal(err)
		}
	}
}

func (s *sandbox) queued() []string {
	s.t.Helper()
	text, err := os.ReadFile(s.queue())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.t.Fatal(err)
	}
	return strings.Fields(string(text))
}

const managed = "[ \"$1\" = ls ] && echo '[{\"version\":\"1.19\"}]' && exit 0\n"

// TestCancelledMiseLookup: a Mise lookup that the caller ended is a run out of time, not a Mise that
// cannot resolve Mix, which would be told once only.
func TestCancelledMiseLookup(t *testing.T) {
	s := newSandbox(t)
	started := filepath.Join(s.root, "mise.started")
	script(t, filepath.Join(s.bin, "mise"), "echo up > '"+started+"'\nexec sleep 5")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go proctreetest.CancelOnMarker(started, cancel) // cancel once Mise runs, so the cancel lands in the lookup
	s.want("a cancelled lookup", s.handleIn(ctx, model.HookEnv{}, whole(s.target)), told("Not checked by Credo (time): lib/a.ex"))
	if s.ranMix() {
		t.Error("mix ran after a cancelled Mise lookup")
	}
}

// TestGeneratedCode: a folder that a tool fills is known by the Mix project it lies in, not by its
// name, and what lies above the project root says nothing.
func TestGeneratedCode(t *testing.T) {
	top := filepath.Join(t.TempDir(), "deps", "node_modules", "p")
	for _, name := range []string{"mix.exs", "apps/web/mix.exs"} {
		path := filepath.Join(top, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]bool{
		"lib/a.ex":                           false,
		"lib/shop/deps/a.ex":                 false,
		"lib/priv/static/a.ex":               false,
		"priv/repo/migrations/a.exs":         false,
		"deps/dep/lib/a.ex":                  true,
		"_build/dev/a.ex":                    true,
		".elixir_ls/a.ex":                    true,
		"priv/static/a.html.heex":            true,
		"apps/web/priv/static/x/a.html.heex": true,
		"apps/web/assets/node_modules/a.ex":  true,
	} {
		t.Run(name, func(t *testing.T) {
			if got := generated(top, filepath.Join(top, filepath.FromSlash(name))); got != want {
				t.Errorf("generated(%s) = %v, want %v", name, got, want)
			}
		})
	}
}

// TestNotAFileToCheck: what is no file to check starts no Mix and is not told.
func TestNotAFileToCheck(t *testing.T) {
	s := newSandbox(t)
	lone := filepath.Join(t.TempDir(), "x.ex")
	if err := os.WriteFile(lone, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dep := s.write("deps/dep/lib/x.ex", "x")
	ev := model.Event{Kind: model.PostEdit, Edits: []model.EditedFile{whole(lone), whole(dep), whole(s.write("assets/x.js", "x"))}}
	if d, err := s.check.Edits()(t.Context(), ev, model.HookEnv{}); err != nil || len(d.Context)+len(d.Block) != 0 || s.ranMix() {
		t.Errorf("the hook = %v, %v, mix ran: %v; want nothing", d, err, s.ranMix())
	}
	var why []any
	for _, e := range s.logEntries(t) {
		why = append(why, e["reason"])
	}
	slices.SortFunc(why, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
	if diff := cmp.Diff([]any{"generated or vendored code", "no folder with mix.exs and lib above it"}, why); diff != "" {
		t.Errorf("log reasons (-want +got):\n%s", diff)
	}
}

func TestFileBudget(t *testing.T) {
	for text, want := range map[string]time.Duration{"7": 7 * time.Second, " 90 ": 90 * time.Second, "0": 0, "-3": 0, "abc": 0, "": 0, "1.5": 0} {
		t.Run(fmt.Sprintf("%q", text), func(t *testing.T) {
			t.Setenv("BUENZLI_CREDO_BUDGET", text)
			if got, ok := fileBudget(); ok != (want > 0) || (ok && got != want) {
				t.Errorf("fileBudget() = %v, %v, want %v", got, ok, want)
			}
		})
	}
}

// TestTheEnvBudgetCapsTheRun: a file that takes longer is told at every edit.
func TestTheEnvBudgetCapsTheRun(t *testing.T) {
	s := newSandbox(t)
	t.Setenv("BUENZLI_CREDO_BUDGET", "1")
	s.mix("exec sleep 10")
	env := model.HookEnv{DataDir: t.TempDir()}
	t0 := time.Now()
	for range 2 {
		s.want("a slow file", s.handleIn(t.Context(), env, whole(s.target)), told("Not checked by Credo (time): lib/a.ex"))
	}
	if took := time.Since(t0); took > 8*time.Second {
		t.Errorf("two runs with a budget of 1 s took %v", took)
	}
	if e := s.logEntries(t)[0]; e["outcome"] != "timeout" || e["runner"] != "mix" {
		t.Errorf("log = %v, want a timeout of mix", e)
	}
}

// TestTheDeadlineFreesTheLock: a hook that ran to its end, with the end of a killed run and the
// lookups after it, is done before another one takes its lock for a left-over (Windows).
func TestTheDeadlineFreesTheLock(t *testing.T) {
	const lookups, putBack = 5 * time.Second, 2 * time.Second // of checkrun
	if last := defaultBudget*time.Millisecond + killWait + lookups + putBack; last >= projlock.StaleAfter {
		t.Errorf("a run may take %v, a lock is stale after %v", last, projlock.StaleAfter)
	}
}

// TestExplain: explain names the command and the decision, and starts neither Credo nor _build.
func TestExplain(t *testing.T) {
	for _, tc := range []struct{ name, mise, want string }{
		{"a run", "", "would run: mix credo --strict --format json --mute-exit-status " + filepath.Join("lib", "a.ex") + " (runner mix; not run by explain)"},
		{"no mix", managed + "[ \"$1\" = which ] && exit 1\nexit 0", "decision: skip, told as not checked: mise cannot resolve mix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			if tc.mise != "" {
				script(t, filepath.Join(s.bin, "mise"), tc.mise)
			}
			rep := explain.New()
			s.handleIn(t.Context(), model.HookEnv{Explain: rep}, whole(s.target))
			if got := rep.String(); !strings.Contains(got, tc.want) {
				t.Errorf("explain = %q, want it to contain %q", got, tc.want)
			}
			if _, err := os.Stat(filepath.Join(s.root, "_build")); s.ranMix() || !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("explain ran mix: %v, _build: %v; want neither", s.ranMix(), err)
			}
		})
	}
}

func TestTheChildsStdoutDoesNotReachOurs(t *testing.T) {
	s := newSandbox(t)
	s.mix("echo noise\n" + report(found("Other", 2, "m")))
	devnull := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	d := s.handle(whole(s.target))
	os.Stdout = devnull
	_ = w.Close()
	buf := make([]byte, 64)
	n, _ := r.Read(buf)
	if n != 0 {
		t.Fatalf("stdout got %q", buf[:n])
	}
	if len(d.Context) != 1 {
		t.Fatalf("%v", d)
	}
}

// TestOnlyFilesOfTheProjectsOwnRun: an issue in a file that `mix credo` does not read is not told, and
// Credo is asked once for the files, only when there is an issue. Without an answer it is told.
func TestOnlyFilesOfTheProjectsOwnRun(t *testing.T) {
	const line = "lib/a.ex:1: m (NoInlineStyle)"
	for name, tc := range map[string]struct {
		files  []string
		err    error
		issues int
		told   bool
		asked  int
	}{
		"listed":                    {files: []string{"config/x.exs", "lib/a.ex"}, issues: 1, told: true, asked: 1},
		"listed as an absolute one": {files: []string{"ROOT/lib/a.ex"}, issues: 1, told: true, asked: 1},
		"listed through a link":     {files: []string{"linked/a.ex"}, issues: 1, told: true, asked: 1},
		"not listed":                {files: []string{"lib/b.ex", "test/a.ex"}, issues: 1, asked: 1},
		"no answer":                 {err: errNoList, issues: 1, told: true, asked: 1},
		"no issue":                  {files: []string{"lib/b.ex"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSandbox(t)
			if err := os.Symlink("lib", filepath.Join(s.root, "linked")); err != nil {
				t.Fatal(err)
			}
			asked := 0
			s.check = check(func(context.Context, string, string, time.Duration, mixrun.Command) ([]issue, error) {
				return slices.Repeat([]issue{found("NoInlineStyle", 1, "m")}, tc.issues), nil
			}, func(_ context.Context, root string, _ time.Duration, _ mixrun.Command) ([]string, error) {
				asked++
				var files []string
				for _, f := range tc.files {
					files = append(files, strings.Replace(f, "ROOT", root, 1))
				}
				return files, tc.err
			})
			got := s.handle(whole(s.target))
			if (len(got.Context) == 1 && strings.Contains(got.Context[0], line)) != tc.told || !tc.told && len(got.Context) != 0 {
				t.Errorf("the hook = %q, want the issue told: %v", got.Context, tc.told)
			}
			if asked != tc.asked {
				t.Errorf("asked for the files %d times, want %d", asked, tc.asked)
			}
		})
	}
}

// TestProjectWithoutCredo: a project that does not use Credo hears nothing of it. One that names it
// where Mix does not find it, as the top of an umbrella, is told why.
func TestProjectWithoutCredo(t *testing.T) {
	const noTask = `echo '** (Mix) The task "credo" could not be found' >&2
exit 1`
	t.Run("not used", func(t *testing.T) {
		s := newSandbox(t)
		s.mix(noTask)
		s.write("mix.lock", "%{}\n")
		s.want("an edit", s.handle(whole(s.target)), model.Decision{})
	})
	for _, name := range []string{"mix.exs", "mix.lock"} {
		t.Run("named in "+name, func(t *testing.T) {
			s := newSandbox(t)
			s.mix(noTask)
			s.write(name, "{:credo, \"~> 1.7\"}\n")
			s.want("an edit", s.handle(whole(s.target)), told("Not checked by Credo (Mix finds no Credo in this project): lib/a.ex"))
		})
	}
	t.Run("named above", func(t *testing.T) {
		top := t.TempDir()
		for name, text := range map[string]string{"mix.lock": "credo", "apps/one/mix.exs": ""} {
			path := filepath.Join(top, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		app := filepath.Join(top, "apps", "one")
		if !namesCredo(top, app) || namesCredo(app, app) {
			t.Errorf("namesCredo = %t with the top, %t without; want true, false", namesCredo(top, app), namesCredo(app, app))
		}
	})
}
