package vetchanged

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gonotice"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
)

// stubTools answers the toolchain calls from fields; vetOut is the JSON of go vet -json.
type stubTools struct {
	rootErr     error
	unformatted bool
	gofmtErr    error
	listErr     error    // go list's error
	left        []string // the names of the files that the build leaves out
	leftErr     error    // the error of the question for them
	vetOut      string
	vetStderr   string // go vet's stderr; with vetCode the run of a package that does not load
	vetCode     int
	vetBlocks   bool                                       // vet waits for ctx to end, then times out
	onVet       func(ctx context.Context, ip string) error // called first by vet; an error is vet's
	onRoot      func()                                     // called by goroot before it returns
	onModule    func() error                               // called by forModule; its error is forModule's
	calls       *[]string
}

func (s stubTools) note(call string) {
	if s.calls != nil {
		*s.calls = append(*s.calls, call)
	}
}

func (s stubTools) goroot(context.Context, string) (string, error) {
	s.note("goroot")
	if s.onRoot != nil {
		s.onRoot()
	}
	return "/goroot", s.rootErr
}

func (s stubTools) forModule(context.Context, string) (tools, error) {
	if s.onModule != nil {
		return s, s.onModule()
	}
	return s, nil
}

func (s stubTools) gofmt(_ context.Context, _, file string) (bool, error) {
	s.note("gofmt " + filepath.Base(file))
	return s.unformatted, s.gofmtErr
}

func (s stubTools) importPath(_ context.Context, mod, dir string) (string, error) {
	return path.Join("example.com/m", filepath.ToSlash(gotool.RelTo(mod, dir))), s.listErr
}

func (s stubTools) leftOut(_ context.Context, _ string, files []string) ([]string, error) {
	var out []string
	for _, f := range files {
		if slices.Contains(s.left, filepath.Base(f)) {
			out = append(out, f)
		}
	}
	return out, s.leftErr
}

func (s stubTools) vet(ctx context.Context, _, ip string) (vetRun, error) {
	s.note("vet " + ip)
	if s.onVet != nil {
		if err := s.onVet(ctx, ip); err != nil {
			return vetRun{}, err
		}
	}
	if s.vetBlocks {
		<-ctx.Done()
		return vetRun{}, errTimeout
	}
	return vetRun{stdout: s.vetOut, stderr: s.vetStderr, code: s.vetCode}, nil
}

// module writes a module (outside Git: every line counts as changed) and returns its root.
func module(t *testing.T, files map[string]string) string {
	t.Helper()
	tree := map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n"}
	for k, v := range files {
		tree[k] = v
	}
	root := write(t, tree)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	return root
}

// logLines sets BUENZLI_GO_LOG to a temp file and returns a reader of its records.
func logLines(t *testing.T) func() []map[string]any {
	t.Helper()
	path := filepath.Join(t.TempDir(), "go.log")
	t.Setenv("BUENZLI_GO_LOG", path)
	return func() []map[string]any {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("log line %q: %v", line, err)
			}
			out = append(out, rec)
		}
		return out
	}
}

func hasRecord(recs []map[string]any, want map[string]any) bool {
	return slices.ContainsFunc(recs, func(r map[string]any) bool {
		for k, v := range want {
			if r[k] != v {
				return false
			}
		}
		return true
	})
}

func edit(root, rel string) model.Event {
	return model.Event{Kind: model.PostEdit, Cwd: root, SessionID: "s1",
		Edits: []model.EditedFile{{Path: filepath.Join(root, filepath.FromSlash(rel)), ByDiff: true}}}
}

// vetJSON is go vet -json output with one printf finding per position (file:line:col).
func vetJSON(posns ...string) string {
	var diags []string
	for _, p := range posns {
		diags = append(diags, fmt.Sprintf(`{"posn": %q, "message": "fmt.Printf format %%d has arg \"x\" of wrong type string"}`, p))
	}
	return `{"example.com/m": {"printf": [` + strings.Join(diags, ", ") + `]}}`
}

var printfLine = vetJSON("a.go:6:14")

func TestHandleReportsVetAndGofmt(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{unformatted: true, vetOut: vetJSON("a.go:6:14", "other/b.go:1:1")}}
	d, err := h.handle(t.Context(), edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
	want := header + "\na.go is not gofmt-formatted; run gofmt -w a.go\na.go:6: fmt.Printf format %d has arg \"x\" of wrong type string"
	if err != nil || len(d.Context) != 1 || d.Context[0] != want || len(d.Block) != 0 {
		t.Errorf("handle = %q, %v, want context %q", d.Context, err, want)
	}
}

// TestGofmtOnOtherPlatformFile: a file this host does not build is formatted all the same; only
// go vet leaves it out.
func TestGofmtOnOtherPlatformFile(t *testing.T) {
	const other = "x_other.go" // the tools of the test leave it out
	tests := []struct {
		name  string
		files map[string]string
		edits []string
		want  []string // the tool calls
	}{
		{"alone", map[string]string{other: "package m\n"}, []string{other},
			[]string{"goroot", "gofmt " + other}},
		{"beside a file of this host", map[string]string{other: "package m\n", "a.go": "package m\n"}, []string{other, "a.go"},
			[]string{"goroot", "gofmt " + other, "gofmt a.go", "vet example.com/m"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			root := module(t, tc.files)
			var calls []string
			h := hook{tools: stubTools{unformatted: true, vetOut: "{}", calls: &calls, left: []string{other}}}
			ev := edit(root, tc.edits[0])
			for _, rel := range tc.edits[1:] {
				ev.Edits = append(ev.Edits, edit(root, rel).Edits...)
			}
			d := mustHandle(t, h, ev, model.HookEnv{DataDir: t.TempDir()})
			if diff := cmp.Diff(tc.want, calls); diff != "" {
				t.Errorf("tool calls (-want +got):\n%s", diff)
			}
			want := header
			for _, rel := range tc.edits {
				want += "\n" + rel + " is not gofmt-formatted; run gofmt -w " + rel
			}
			want += "\nNot checked (go vet: not in this host's build): " + tc.edits[0]
			if diff := cmp.Diff([]string{want}, d.Context); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
			// the first edit of each row is the file this host does not build
			skipped := map[string]any{"tool": "vet", "file": tc.edits[0], "outcome": "skipped", "reason": string(reasonBuildIgnored)}
			if recs := logs(); !hasRecord(recs, skipped) {
				t.Errorf("log = %v, want a record %v", recs, skipped)
			}
		})
	}
}

func TestRepeatSuppressedInTheSession(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetOut: printfLine}}
	env := model.HookEnv{DataDir: t.TempDir()}
	first := mustHandle(t, h, edit(root, "a.go"), env)
	second := mustHandle(t, h, edit(root, "a.go"), env)
	if len(first.Context) != 1 || len(second.Context) != 0 {
		t.Errorf("handle twice = %q then %q, want one message then none", first.Context, second.Context)
	}
}

// TestRepeatToldToEachAgent: a subagent has its own reported set, so a finding told to the main
// agent is told to a subagent of the same session, once.
func TestRepeatToldToEachAgent(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetOut: printfLine}}
	env := model.HookEnv{DataDir: t.TempDir()}
	sub := edit(root, "a.go")
	sub.AgentID = "agent-1"
	mainRun := mustHandle(t, h, edit(root, "a.go"), env)
	first := mustHandle(t, h, sub, env)
	second := mustHandle(t, h, sub, env)
	if len(mainRun.Context) != 1 || len(first.Context) != 1 || len(second.Context) != 0 {
		t.Errorf("handle main, subagent, subagent = %q, %q, %q, want one message each for main and the first subagent run", mainRun.Context, first.Context, second.Context)
	}
}

// TestCutFindingsComeLater: only the findings the message shows count as told; the ones past
// the cap are shown by the next run.
func TestCutFindingsComeLater(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	var posns []string
	for i := 1; i <= maxFindings+2; i++ {
		posns = append(posns, fmt.Sprintf("a.go:%d:1", i))
	}
	h := hook{tools: stubTools{vetOut: vetJSON(posns...)}}
	env := model.HookEnv{DataDir: t.TempDir()}
	first := mustHandle(t, h, edit(root, "a.go"), env)
	if len(first.Context) != 1 || strings.Count(first.Context[0], "\na.go:") != maxFindings ||
		!strings.HasSuffix(first.Context[0], "\n(2 more not shown)") {
		t.Fatalf("first handle(14 findings) = %q, want 12 findings and (2 more not shown)", first.Context)
	}
	second := mustHandle(t, h, edit(root, "a.go"), env)
	if len(second.Context) != 1 || strings.Count(second.Context[0], "\na.go:") != 2 ||
		!strings.Contains(second.Context[0], "\na.go:13:") || !strings.Contains(second.Context[0], "\na.go:14:") {
		t.Errorf("second handle = %q, want the 2 findings cut before", second.Context)
	}
	if third := mustHandle(t, h, edit(root, "a.go"), env); len(third.Context) != 0 {
		t.Errorf("third handle = %q, want nothing", third.Context)
	}
}

// TestRecordsOnlyShown: with room for the header, the "more" line and one of three findings, the
// message shows one and records one; a call with ample room shows the other two.
func TestRecordsOnlyShown(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetOut: vetJSON("a.go:1:1", "a.go:2:1", "a.go:3:1")}}
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	line := "\na.go:1: fmt.Printf format %d has arg \"x\" of wrong type string"
	room := b.Len(header) + b.Len(line) + b.Len("\n(NN more not shown)")
	dataDir := t.TempDir()
	first := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: dataDir, Budget: b, Room: room})
	if want := header + line + "\n(2 more not shown)"; len(first.Context) != 1 || first.Context[0] != want {
		t.Fatalf("first handle(room for 1 of 3) = %q, want %q", first.Context, want)
	}
	rest := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: dataDir, Budget: b, Room: 10000})
	if len(rest.Context) != 1 || strings.Count(rest.Context[0], "\na.go:") != 2 ||
		strings.Contains(rest.Context[0], "\na.go:1:") || strings.Contains(rest.Context[0], "more not shown") {
		t.Errorf("second handle(ample room) = %q, want the 2 findings cut before", rest.Context)
	}
}

// TestMoreLineKeepsItsRoom: the room holds two of three findings but not the closing count after
// them, so one finding is shown and the count says two more.
func TestMoreLineKeepsItsRoom(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetOut: vetJSON("a.go:1:1", "a.go:2:1", "a.go:3:1")}}
	b := model.Budget{Unit: model.Bytes, Max: 10000}
	line := "\na.go:1: fmt.Printf format %d has arg \"x\" of wrong type string"
	room := b.Len(header) + 2*b.Len(line) + b.Len("\n(1 more not shown)") - 1
	got := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: room})
	if want := header + line + "\n(2 more not shown)"; len(got.Context) != 1 || got.Context[0] != want {
		t.Errorf("handle(room for 2 of 3 without the count) = %q, want %q", got.Context, want)
	}
}

// TestToolchainAndMissingGoAreTold: the skip is logged and, since no setup item reports a missing
// toolchain or go, told once per agent of a session with the folders of the edited files.
func TestToolchainAndMissingGoAreTold(t *testing.T) {
	for _, tc := range []struct {
		name, reason, notice string
		err                  error
	}{
		{"toolchain", "toolchain not available", "Not checked (toolchain not available): ., sub", fmt.Errorf("%w: go.mod requires go >= 1.99", gotool.ErrToolchain)},
		{"no go", "no go binary", "Not checked (no go binary): ., sub", errNoGo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			root := module(t, map[string]string{"a.go": "package m\n", "sub/b.go": "package b\n"})
			h := hook{tools: stubTools{rootErr: tc.err, vetOut: printfLine}}
			ev := edit(root, "a.go")
			ev.Edits = append(ev.Edits, edit(root, "sub/b.go").Edits...)
			env := model.HookEnv{DataDir: t.TempDir()}
			if d := mustHandle(t, h, ev, env); len(d.Context) != 1 || d.Context[0] != tc.notice {
				t.Errorf("handle = %q, want [%q]", d.Context, tc.notice)
			}
			if d := mustHandle(t, h, ev, env); len(d.Context) != 0 {
				t.Errorf("handle(again) = %q, want silence", d.Context)
			}
			if recs := logs(); !hasRecord(recs, map[string]any{"outcome": "skipped", "reason": tc.reason}) {
				t.Errorf("log = %v, want a skipped record with reason %q", recs, tc.reason)
			}
		})
	}
}

// TestOverCapIsTold: go list and go vet with output over the cap name the package folder once; a
// gofmt finding of the same run is told before it.
func TestOverCapIsTold(t *testing.T) {
	over := func(context.Context, string) error { return errCut }
	for _, tc := range []struct {
		name  string
		tools stubTools
		want  func(root string) string
	}{
		{"go vet", stubTools{onVet: over}, func(string) string { return "Not checked (output over the cap): sub" }},
		{"go list", stubTools{listErr: errCut}, func(string) string { return "Not checked (output over the cap): sub" }},
		{"go env", stubTools{rootErr: errCut}, func(string) string { return "Not checked (output over the cap): sub" }},
		{"beside a finding", stubTools{onVet: over, unformatted: true}, func(string) string {
			b := filepath.Join("sub", "b.go")
			return header + "\n" + b + " is not gofmt-formatted; run gofmt -w " + b + "\nNot checked (output over the cap): sub"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"sub/b.go": "package b\n"})
			d := mustHandle(t, hook{tools: tc.tools}, edit(root, "sub/b.go"), model.HookEnv{DataDir: t.TempDir()})
			if want := tc.want(root); len(d.Context) != 1 || d.Context[0] != want {
				t.Errorf("handle = %q, want [%q]", d.Context, want)
			}
		})
	}
}

func TestOverCapIsToldOnce(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{onVet: func(context.Context, string) error { return errCut }}}
	env := model.HookEnv{DataDir: t.TempDir()}
	if d := mustHandle(t, h, edit(root, "a.go"), env); len(d.Context) != 1 {
		t.Fatalf("handle = %q, want the notice", d.Context)
	}
	if d := mustHandle(t, h, edit(root, "a.go"), env); len(d.Context) != 0 {
		t.Errorf("handle(again) = %q, want silence", d.Context)
	}
}

// TestNotCheckedNoticeNeedsRoom: the notice never takes the room of a finding, and a notice that
// did not fit is told by a later run.
func TestNotCheckedNoticeNeedsRoom(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{unformatted: true, onVet: func(context.Context, string) error { return errCut }}}
	data := t.TempDir()
	want := header + "\na.go is not gofmt-formatted; run gofmt -w a.go"
	env := model.HookEnv{DataDir: data, Budget: model.Budget{Unit: model.Bytes, Max: 1000}, Room: len(want) + 5}
	if d := mustHandle(t, h, edit(root, "a.go"), env); len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("handle(room for the finding) = %q, want [%q]", d.Context, want)
	}
	env.Room = 1000
	const notice = "Not checked (output over the cap): ."
	if d := mustHandle(t, h, edit(root, "a.go"), env); len(d.Context) != 1 || d.Context[0] != notice {
		t.Errorf("handle(next run) = %q, want [%q]", d.Context, notice)
	}
	env.Room = 5
	env.DataDir = t.TempDir()
	if d := mustHandle(t, h, edit(root, "a.go"), env); len(d.Context) != 0 {
		t.Errorf("handle(no room at all) = %q, want silence", d.Context)
	}
}

func TestVetTimeoutIsTold(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tools stubTools
	}{
		{"go vet", stubTools{vetBlocks: true}},
		{"gofmt", stubTools{gofmtErr: errTimeout}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n"})
			h := hook{tools: tc.tools, total: 200 * time.Millisecond}
			d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
			if want := "Not checked (time): ."; len(d.Context) != 1 || d.Context[0] != want {
				t.Errorf("handle = %q, want [%q]", d.Context, want)
			}
		})
	}
}

// TestLookupTimeoutIsTold: a file whose changed lines were not looked up in time was not checked.
func TestLookupTimeoutIsTold(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	t0 := time.Now()
	late := false
	h := hook{ // the clock jumps past the deadline once go env has answered
		tools: stubTools{onRoot: func() { late = true }},
		clock: func() time.Time {
			if late {
				return t0.Add(time.Hour)
			}
			return t0
		},
	}
	logs := logLines(t)
	d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
	if want := "Not checked (time): ."; len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("handle = %q, want [%q]", d.Context, want)
	}
	if want := map[string]any{"tool": "gofmt", "file": "a.go", "outcome": "skipped", "reason": "time"}; !hasRecord(logs(), want) {
		t.Errorf("log = %v, want a record %v", logs(), want)
	}
}

// failingGit puts a git first on PATH that ends with exit 128 when arg is one of its arguments.
func failingGit(t *testing.T, arg string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake git is a shell script")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" " + arg + " \"*) exit 128;; esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
}

// TestGitFailureIsTold: a file that git cannot compare with HEAD is named once, and the other files
// of its folder are checked.
func TestGitFailureIsTold(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "b.go": "package m\n"})
	vet := `{"m":{"printf":[{"posn":"a.go:1:1","message":"in a"},{"posn":"b.go:1:1","message":"in b"}]}}`
	h := hook{tools: stubTools{vetOut: vet}}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	failingGit(t, "a.go")
	env := model.HookEnv{DataDir: t.TempDir()}
	want := header + "\nb.go:1: in b\nNot checked (git failed): a.go"
	both := edit(root, "a.go")
	both.Edits = append(both.Edits, edit(root, "b.go").Edits...)
	d := mustHandle(t, h, both, env)
	if diff := cmp.Diff([]string{want}, d.Context); diff != "" {
		t.Errorf("handle (-want +got):\n%s", diff)
	}
	if d := mustHandle(t, h, edit(root, "a.go"), env); len(d.Context) != 0 {
		t.Errorf("second handle = %q, want silence", d.Context)
	}
}

// TestRequeuedFilesAreNotTold: files the deadline cut off but queued again are checked by the next
// run, so no notice names them; the edited files are not queued again and are named.
func TestRequeuedFilesAreNotTold(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "sub/b.go": "package b\n"})
	data := t.TempDir()
	h := hook{tools: stubTools{vetBlocks: true}, total: 300 * time.Millisecond}
	_, queue := h.statePaths(data, root)
	if err := os.MkdirAll(filepath.Dir(queue), 0o700); err != nil {
		t.Fatal(err)
	}
	if !enqueue(t.Context(), &projlock.PutBack{}, root, queue, []string{filepath.Join(root, "sub", "b.go")}) {
		t.Fatal("enqueue failed")
	}
	d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: data})
	if want := "Not checked (time): ."; len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("handle = %q, want [%q]", d.Context, want)
	}
}

// TestQueuedForTheNextRunIsNotTold: a run cut off before its first check, in go env or in the
// go.work question, queues its files; without a queue they are dropped and named.
func TestQueuedForTheNextRunIsNotTold(t *testing.T) {
	pass := func() { time.Sleep(300 * time.Millisecond) }
	for _, tc := range []struct {
		name  string
		tools stubTools
	}{
		{"go env", stubTools{rootErr: errTimeout, onRoot: pass}},
		{"go.work", stubTools{onModule: func() error { pass(); return nil }}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n"})
			h := hook{tools: tc.tools, total: 200 * time.Millisecond}
			if d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()}); len(d.Context) != 0 {
				t.Errorf("handle = %q, want silence", d.Context)
			}
			h.cacheDir = func() (string, error) { return "", errors.New("no cache folder") }
			d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{})
			if want := "Not checked (time): ."; len(d.Context) != 1 || d.Context[0] != want {
				t.Errorf("handle(no state folder) = %q, want [%q]", d.Context, want)
			}
		})
	}
}

// TestUnchangedFileIsNotTold: a file without changed lines has nothing to check.
func TestUnchangedFileIsNotTold(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if d := mustHandle(t, hook{tools: stubTools{}}, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()}); len(d.Context) != 0 {
		t.Errorf("handle(unchanged file) = %q, want silence", d.Context)
	}
}

func TestUndecodableVetOutputLogsTheDecodeKind(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetOut: "a.go:1:1: not json\n"}}
	mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
	if recs := logs(); !hasRecord(recs, map[string]any{"tool": "vet", "outcome": "error", "error": "decode"}) {
		t.Errorf("log = %v, want a vet error record of kind decode", recs)
	}
}

func TestDeadlineEndsTheRun(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetBlocks: true}, total: 200 * time.Millisecond}
	t0 := time.Now()
	d, err := h.handle(t.Context(), edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
	if err != nil || len(d.Context) != 1 {
		t.Errorf("handle = %q, %v, want the not-checked notice alone", d.Context, err)
	}
	if elapsed := time.Since(t0); elapsed > 5*time.Second {
		t.Errorf("handle took %v, want about the 200 ms budget", elapsed)
	}
	if recs := logs(); !hasRecord(recs, map[string]any{"tool": "vet", "outcome": "timeout"}) {
		t.Errorf("log = %v, want a vet timeout record", recs)
	}
}

func TestBusyLockQueuesAndTheNextRunDrains(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "b/b.go": "package b\n"})
	data := t.TempDir()
	h := hook{wait: 50 * time.Millisecond}
	lock, queue := h.statePaths(data, root)
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	release, got, err := projlock.Acquire(t.Context(), lock)
	if err != nil || !got {
		t.Fatalf("Acquire(%s) = %v, %v", lock, got, err)
	}
	var calls []string
	h.tools = stubTools{calls: &calls}
	if d := mustHandle(t, h, edit(root, "b/b.go"), model.HookEnv{DataDir: data}); len(d.Context) != 0 || len(calls) != 0 {
		t.Errorf("handle with the lock held = %q, calls %v; want silence and no tool run", d.Context, calls)
	}
	if _, err := os.Stat(queue); err != nil {
		t.Errorf("queue %s: %v, want the queued file", queue, err)
	}
	release()
	mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: data})
	want := []string{"goroot", "gofmt a.go", "gofmt b.go", "vet example.com/m", "vet example.com/m/b"}
	if !slices.Equal(calls, want) {
		t.Errorf("calls after the lock was free = %v, want %v", calls, want)
	}
}

func TestNoStateFolderRunsWithoutLock(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetOut: printfLine}, cacheDir: func() (string, error) { return "", errors.New("no cache") }}
	d, err := h.handle(t.Context(), edit(root, "a.go"), model.HookEnv{})
	if err != nil || len(d.Context) != 1 {
		t.Errorf("handle without a data folder = %q, %v, want the message", d.Context, err)
	}
	if recs := logs(); !hasRecord(recs, map[string]any{"outcome": "unlocked"}) {
		t.Errorf("log = %v, want an unlocked record", recs)
	}
}

func TestSkippedFilesRunNothing(t *testing.T) {
	root := module(t, map[string]string{"gen.go": "// Code generated by x. DO NOT EDIT.\n\npackage m\n", "x.txt": "x", "testdata/t.go": "package t\n"})
	outside := module(t, map[string]string{"o.go": "package m\n"})
	var calls []string
	h := hook{tools: stubTools{calls: &calls, vetOut: printfLine}}
	ev := model.Event{Kind: model.PostEdit, Root: root, Cwd: root, Edits: []model.EditedFile{
		{Path: filepath.Join(root, "gen.go")}, {Path: filepath.Join(root, "x.txt")},
		{Path: filepath.Join(root, "testdata", "t.go")}, {Path: filepath.Join(outside, "o.go")},
	}}
	if d, err := h.handle(t.Context(), ev, model.HookEnv{DataDir: t.TempDir()}); err != nil || len(d.Context) != 0 || len(calls) != 0 {
		t.Errorf("handle = %q, %v, calls %v; want nothing run", d.Context, err, calls)
	}
}

func TestOtherEventsDoNothing(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	var calls []string
	ev := edit(root, "a.go")
	ev.Kind = model.PreShell
	if d := mustHandle(t, hook{tools: stubTools{calls: &calls}}, ev, model.HookEnv{}); len(d.Context) != 0 || len(calls) != 0 {
		t.Errorf("handle(pre_shell) = %q, calls %v; want nothing", d.Context, calls)
	}
}

func TestRenderCapsAtTwelve(t *testing.T) {
	var ks []reported.Key
	for i := 1; i <= 14; i++ {
		ks = append(ks, reported.Key{File: "/p/a.go", Line: i, Message: "m"})
	}
	got := render(nil, ks, 12, "/p", "/p")
	lines := strings.Split(got, "\n")
	if len(lines) != 1+maxFindings+1 || lines[0] != header || lines[1] != "a.go:1: m" || lines[len(lines)-1] != "(2 more not shown)" {
		t.Errorf("render(14 findings) = %q, want the header, 12 lines and (2 more not shown)", got)
	}
}

// queuePathAt creates the state folder of root's module in data and returns its queue file; it
// takes no lock, the hook under test is the holder.
func queuePathAt(t *testing.T, h hook, data, root string) (queue string) {
	t.Helper()
	lock, queue := h.statePaths(data, root)
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	return queue
}

func TestHolderDrainsFilesQueuedWhileChecking(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "b/b.go": "package b\n"})
	data := t.TempDir()
	queue := queuePathAt(t, hook{}, data, root)
	var calls []string
	enqueued := false
	onVet := func(context.Context, string) error {
		if enqueued {
			return nil
		}
		enqueued = true // another hook run, finding the lock busy, queues b.go meanwhile
		return projlock.Enqueue(t.Context(), queue, filepath.Join(root, "b", "b.go"))
	}
	h := hook{tools: stubTools{calls: &calls, onVet: onVet}}
	if _, err := h.handle(t.Context(), edit(root, "a.go"), model.HookEnv{DataDir: data}); err != nil {
		t.Fatal(err)
	}
	want := []string{"goroot", "gofmt a.go", "vet example.com/m", "gofmt b.go", "vet example.com/m/b"}
	if !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v (b.go checked by the holder)", calls, want)
	}
	if left, err := projlock.Drain(t.Context(), queue); err != nil || len(left) != 0 {
		t.Errorf("queue after the run = %v, %v; want empty", left, err)
	}
}

func TestQueueLeftForTheNextRunAtTheDeadline(t *testing.T) {
	tests := []struct {
		name   string
		margin time.Duration
		// endAtB ends the run when the vet of package b starts (the caller's ctx, as the deadline
		// does), so no case waits on a real budget.
		endAtB bool
		want   []string // calls
	}{
		// b.go is queued during the check of a.go, then the deadline is within the margin: not drained.
		{"queued near the deadline stays", time.Hour, false, []string{"goroot", "gofmt a.go", "vet example.com/m"}},
		// b.go is drained, then its check runs into the deadline: queued again.
		{"drained then cut off is queued again", time.Millisecond, true,
			[]string{"goroot", "gofmt a.go", "vet example.com/m", "gofmt b.go", "vet example.com/m/b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n", "b/b.go": "package b\n"})
			data := t.TempDir()
			queue := queuePathAt(t, hook{}, data, root)
			bPath := filepath.Join(root, "b", "b.go")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			onVet := func(_ context.Context, ip string) error {
				if ip != "example.com/m/b" {
					return projlock.Enqueue(t.Context(), queue, bPath)
				}
				if tc.endAtB {
					cancel()
					return errTimeout
				}
				return nil
			}
			var calls []string
			h := hook{tools: stubTools{calls: &calls, onVet: onVet}, margin: tc.margin}
			if _, err := h.handle(ctx, edit(root, "a.go"), model.HookEnv{DataDir: data}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(calls, tc.want) {
				t.Errorf("calls = %v, want %v", calls, tc.want)
			}
			if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, []string{bPath}) {
				t.Errorf("queue after the run = %v, %v; want [%s]", left, err, bPath)
			}
		})
	}
}

// The run ends (here: the caller's ctx, as the deadline does) while goroot runs, and goroot still
// answers: no check has run, so the edited file is queued for the next run.
func TestRunEndedAfterGorootQueuesTheEditedFiles(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	data := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls []string
	logs := logLines(t)
	asked := false
	h := hook{tools: stubTools{calls: &calls, onRoot: cancel, onModule: func() error { asked = true; return nil }}}
	if _, err := h.handle(ctx, edit(root, "a.go"), model.HookEnv{DataDir: data}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"goroot"}; !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v (no check after the run ended)", calls, want)
	}
	if asked {
		t.Error("forModule was called after the run ended, want no go.work question")
	}
	if want := map[string]any{"outcome": "timeout", "step": "goroot", "requeued": float64(1)}; !hasRecord(logs(), want) {
		t.Errorf("log %v, want a record %v", logs(), want)
	}
	_, queue := h.statePaths(data, root)
	want := []string{filepath.Join(root, "a.go")}
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, want) {
		t.Errorf("queue after the run = %v, %v; want %v", left, err, want)
	}
}

func TestLockWaitEndedByTheDeadlineQueuesTheFiles(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	data := t.TempDir()
	h := hook{wait: time.Minute, total: 300 * time.Millisecond}
	lock, queue := h.statePaths(data, root)
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	release, got, err := projlock.Acquire(t.Context(), lock)
	if err != nil || !got {
		t.Fatalf("Acquire(%s) = %v, %v", lock, got, err)
	}
	defer release()
	var calls []string
	h.tools = stubTools{calls: &calls}
	if d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: data}); len(d.Context) != 0 || len(calls) != 0 {
		t.Errorf("handle = %q, calls %v; want silence and no tool run", d.Context, calls)
	}
	want := []string{filepath.Join(root, "a.go")}
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, want) {
		t.Errorf("queue = %v, %v; want %v", left, err, want)
	}
}

// mustHandle is h.handle(ev, env) for a test whose later checks need a decision: an error ends
// the test.
func mustHandle(t *testing.T, h hook, ev model.Event, env model.HookEnv) model.Decision {
	t.Helper()
	d, err := h.handle(t.Context(), ev, env)
	if err != nil {
		t.Fatalf("handle(%v) = %v, want no error", ev.Edits, err)
	}
	return d
}

// modLookupStderr is go vet's stderr (exit 1) for a package whose dependency is not in the module
// cache, under GOPROXY=off.
const modLookupStderr = "go: downloading example.com/dep v1.0.0\na.go:9:2: module lookup disabled by GOPROXY=off\n"

// noticeOf is the notice for the module at the project root.
var noticeOf = "Go checks skipped in the module at the project root: its dependencies are not in the module cache (the hooks never download). Run go mod download there, then the checks resume."

// TestModulesMissingToldOnce: a package go vet cannot load for want of the module cache is logged
// as modules_missing and told once per agent of a session per module, also to a subagent.
func TestModulesMissingToldOnce(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetStderr: modLookupStderr, vetCode: 1}}
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := edit(root, "a.go")
	ev.Root = root
	first := mustHandle(t, h, ev, env)
	if len(first.Context) != 1 || first.Context[0] != noticeOf {
		t.Errorf("handle(modules missing) = %q, want [%q]", first.Context, noticeOf)
	}
	if second := mustHandle(t, h, ev, env); len(second.Context) != 0 {
		t.Errorf("handle(modules missing, again) = %q, want silence", second.Context)
	}
	sub := ev
	sub.AgentID = "agent-1"
	if d := mustHandle(t, h, sub, env); len(d.Context) != 1 {
		t.Errorf("handle(modules missing, subagent) = %q, want the notice", d.Context)
	}
	if unseen := reported.Open(env.DataDir, "s1", "").Unseen(t.Context(), []reported.Key{gonotice.Key(root, gonotice.CacheMissing)}); len(unseen) != 0 {
		t.Errorf("gonotice.Key(root, CacheMissing) unseen after the notice, want it recorded (the key staticcheck_commit shares)")
	}
	want := map[string]any{"tool": "vet", "outcome": "skipped", "reason": "modules_missing",
		"detail": "a.go:9:2: module lookup disabled by GOPROXY=off"}
	if recs := logs(); !hasRecord(recs, want) {
		t.Errorf("log = %v, want a record %v", recs, want)
	}
}

// TestVetGoListModuleMissing: a module below go 1.17 fails in go list, not in go vet, when its
// dependency is not in the module cache; the cause is told all the same.
func TestVetGoListModuleMissing(t *testing.T) {
	logs := logLines(t)
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOWORK", "off")
	const sum = "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	root := module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.16\n\nrequire example.com/dep v1.0.0\n",
		"go.sum": "example.com/dep v1.0.0 " + sum + "\nexample.com/dep v1.0.0/go.mod " + sum + "\n",
		"a.go":   "package m\n\nimport \"example.com/dep\"\n\nfunc f() { dep.Do() }\n",
	})
	ev := edit(root, "a.go")
	ev.Root = root
	d := mustHandle(t, hook{}, ev, model.HookEnv{DataDir: t.TempDir()})
	if len(d.Context) != 1 || d.Context[0] != noticeOf {
		t.Errorf("handle(go 1.16, empty module cache) = %q, want [%q]", d.Context, noticeOf)
	}
	want := map[string]any{"tool": "vet", "outcome": "skipped", "reason": "modules_missing"}
	if recs := logs(); !hasRecord(recs, want) {
		t.Errorf("log = %v, want a record %v", recs, want)
	}
}

// TestModulesMissingKeyFollowsSymlinks: a module reached through a symlink records the key of its
// resolved root, the one staticcheck_commit derives from Git.
func TestModulesMissingKeyFollowsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	root := module(t, map[string]string{"a.go": "package m\n"})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	h := hook{tools: stubTools{vetStderr: modLookupStderr, vetCode: 1}}
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := edit(link, "a.go")
	ev.Root = link
	if d := mustHandle(t, h, ev, env); len(d.Context) != 1 || d.Context[0] != noticeOf {
		t.Errorf("handle(symlinked module) = %q, want [%q]", d.Context, noticeOf)
	}
	if unseen := reported.Open(env.DataDir, "s1", "").Unseen(t.Context(), []reported.Key{gonotice.Key(root, gonotice.CacheMissing)}); len(unseen) != 0 {
		t.Errorf("gonotice.Key(resolved root, CacheMissing) unseen after a notice through the symlink, want it recorded")
	}
}

// TestDownloadLineWithCompileErrorStaysSilent: a go: downloading line next to a genuine compile
// error is not the missing-cache cause.
func TestDownloadLineWithCompileErrorStaysSilent(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetStderr: "go: downloading example.com/dep v1.0.0\n# example.com/m\nvet: ./a.go:3:2: undefined: x\n", vetCode: 1}}
	if d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()}); len(d.Context) != 0 {
		t.Errorf("handle(downloading + undefined: x) = %q, want silence", d.Context)
	}
	if recs := logs(); hasRecord(recs, map[string]any{"reason": "modules_missing"}) || !hasRecord(recs, map[string]any{"reason": "does not compile"}) {
		t.Errorf("log = %v, want does not compile and no modules_missing", recs)
	}
}

// TestModulesMissingWithGofmtFinding: the gofmt finding (no dependency needed) is still told,
// after the notice; the notice does not count against the cap of findings.
func TestModulesMissingWithGofmtFinding(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "sub/go.mod": "module example.com/sub\n\ngo 1.22\n", "sub/b.go": "package b\n"})
	h := hook{tools: stubTools{unformatted: true, vetStderr: modLookupStderr, vetCode: 1}}
	ev := edit(root, "sub/b.go")
	ev.Root = root
	d := mustHandle(t, h, ev, model.HookEnv{DataDir: t.TempDir()})
	want := "Go checks skipped in the module at sub: its dependencies are not in the module cache (the hooks never download). Run go mod download there, then the checks resume.\n" +
		header + "\n" + filepath.Join("sub", "b.go") + " is not gofmt-formatted; run gofmt -w " + filepath.Join("sub", "b.go")
	if len(d.Context) != 1 || d.Context[0] != want {
		t.Errorf("handle(modules missing in sub, unformatted) = %q, want [%q]", d.Context, want)
	}
}

// TestGenuineCompileErrorStaysSilent: a package that does not compile for its own reasons keeps
// the silent "does not compile" skip.
func TestGenuineCompileErrorStaysSilent(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetStderr: "# example.com/m\nvet: ./a.go:3:2: undefined: x\n", vetCode: 1}}
	if d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()}); len(d.Context) != 0 {
		t.Errorf("handle(undefined: x) = %q, want silence", d.Context)
	}
	want := map[string]any{"tool": "vet", "outcome": "skipped", "reason": "does not compile"}
	if recs := logs(); !hasRecord(recs, want) || hasRecord(recs, map[string]any{"reason": "modules_missing"}) {
		t.Errorf("log = %v, want a record %v and none modules_missing", recs, want)
	}
}

// TestOwnPackageImportStaysSilent: an import of a missing package of the module itself is a
// compile error, not a dependency to get.
func TestOwnPackageImportStaysSilent(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": "package m\n"})
	const stderr = "a.go:3:8: no required module provides package example.com/m/nothing; to add it:\n\tgo get example.com/m/nothing\n"
	h := hook{tools: stubTools{vetStderr: stderr, vetCode: 1}}
	if d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()}); len(d.Context) != 0 {
		t.Errorf("handle(missing own package) = %q, want silence", d.Context)
	}
	want := map[string]any{"tool": "vet", "outcome": "skipped", "reason": "does not compile"}
	if recs := logs(); !hasRecord(recs, want) {
		t.Errorf("log = %v, want a record %v", recs, want)
	}
}

// holdGuard holds the guard of the queue file at queue (projlock's lock next to it) and releases
// it after d, as another hook run reading or writing the queue would.
func holdGuard(t *testing.T, queue string, d time.Duration) {
	t.Helper()
	release, got, err := projlock.Acquire(t.Context(), projlock.GuardPath(queue))
	if err != nil || !got {
		t.Fatalf("Acquire(%s) = %v, %v", projlock.GuardPath(queue), got, err)
	}
	timer := time.AfterFunc(d, release)
	t.Cleanup(func() {
		if timer.Stop() {
			release()
		}
	})
}

func TestPutBackAfterTheDeadlineWaitsForABusyGuard(t *testing.T) {
	queue := filepath.Join(t.TempDir(), "m.queue")
	holdGuard(t, queue, 50*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the hook's deadline has passed
	files := []string{"/m/a.go", "/m/b.go"}
	if !enqueue(ctx, &projlock.PutBack{}, "/m", queue, files) {
		t.Errorf("enqueue(done ctx, busy guard) = false, want true")
	}
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, files) {
		t.Errorf("queue = %v, %v; want %v", left, err, files)
	}
}

// TestModuleReachedAfterTheDeadlineQueuesItsFiles: the lock is free, but the deadline has passed
// when the run reaches the module, so the toolchain step fails; the edited files are queued for
// the next run, not lost.
func TestModuleReachedAfterTheDeadlineQueuesItsFiles(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n", "b.go": "package m\n"})
	data := t.TempDir()
	h := hook{tools: stubTools{rootErr: errTimeout}}
	_, queue := h.statePaths(data, root)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the run's deadline has passed
	files := []string{filepath.Join(root, "a.go"), filepath.Join(root, "b.go")}
	if out := h.checkModule(ctx, &projlock.PutBack{}, data, "", root, files, &gonotice.Unchecked{}); len(out) != 0 {
		t.Errorf("checkModule(done ctx) = %v, want no findings", out)
	}
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, files) {
		t.Errorf("queue = %v, %v; want %v", left, err, files)
	}
}

// TestPutBackBoundPerRun: the deadline has passed and ten modules each have files to put back,
// each behind its queue's held guard. Only the first put-back waits (putBackWait); the other nine
// are skipped at once, so the run ends within putBackWait and a second, not ten times it. Each
// module logs its failed queue write as a timeout.
func TestPutBackBoundPerRun(t *testing.T) {
	logs := logLines(t)
	data := t.TempDir()
	h := hook{tools: stubTools{rootErr: errTimeout}}
	// An expired deadline, not one a nanosecond ahead: on a coarse clock (Windows) the first module still has time then.
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer cancel()
	var roots []string
	ev := model.Event{Kind: model.PostEdit, SessionID: "s1"}
	for range 10 {
		root := module(t, map[string]string{"a.go": "package m\n"})
		roots = append(roots, root)
		ev.Edits = append(ev.Edits, model.EditedFile{Path: filepath.Join(root, "a.go"), ByDiff: true})
		_, queue := h.statePaths(data, root)
		if err := os.MkdirAll(filepath.Dir(queue), 0o700); err != nil {
			t.Fatal(err)
		}
		holdGuard(t, queue, time.Minute)
	}
	ev.Cwd = roots[0]
	t0 := time.Now()
	// the files that could not be queued are dropped, so each module's are named as not checked
	d, err := h.handle(ctx, ev, model.HookEnv{DataDir: data})
	if err != nil || len(d.Context) != 1 || strings.Count(d.Context[0], "Not checked (time): ") != len(roots) {
		t.Errorf("handle(ten modules past the deadline) = %q, %v, want a not-checked line per module", d.Context, err)
	}
	if el := time.Since(t0); el > putBackWait+time.Second {
		t.Errorf("handle(ten modules, held guards) took %v; want under %v", el, putBackWait+time.Second)
	}
	recs := logs()
	for _, root := range roots {
		want := map[string]any{"module": root, "outcome": "error", "step": "queue", "error": "timeout"}
		if !hasRecord(recs, want) {
			t.Errorf("log = %v, want a record %v", recs, want)
		}
	}
}

// TestVetModuleOutsideWorkspace: a module beside the ones go.work lists is checked, and one that
// go.work lists still loads the sibling module it needs.
func TestVetModuleOutsideWorkspace(t *testing.T) {
	const printf = "\nimport \"fmt\"\n\nfunc F() { fmt.Printf(\"%d\", \"x\") }\n"
	tests := []struct{ name, work, modFile, file string }{
		{"not listed", "go 1.22\n\nuse ./a\n", "module example.com/b\n\ngo 1.22\n", "package b\n" + printf},
		{"listed, needs a", "go 1.22\n\nuse (\n\t./a\n\t./b\n)\n", "module example.com/b\n\ngo 1.22\n\nrequire example.com/a v0.0.0\n",
			"package b\n\nimport _ \"example.com/a\"\n" + printf},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOFLAGS", "")
			t.Setenv("GOWORK", "")
			logs := logLines(t)
			root := module(t, map[string]string{"go.work": tc.work, "a/go.mod": "module example.com/a\n\ngo 1.22\n", "a/a.go": "package a\n",
				"b/go.mod": tc.modFile, "b/b.go": tc.file})
			d := mustHandle(t, hook{}, edit(root, "b/b.go"), model.HookEnv{DataDir: t.TempDir()})
			if len(d.Context) != 1 || !strings.Contains(d.Context[0], "fmt.Printf format %d has arg \"x\" of wrong type string") {
				t.Errorf("handle(printf bug in b) = %q, want the finding", d.Context)
			}
			if recs := logs(); !hasRecord(recs, map[string]any{"tool": "vet", "outcome": "checked", "issues": float64(1)}) {
				t.Errorf("log = %v, want vet checked with 1 issue", recs)
			}
		})
	}
}

// TestUnknownWorkspaceIsLoggedOnce: when the go.work question has no answer the module is checked
// in the environment as it is, with one line in the log; it is asked once for all its packages.
func TestUnknownWorkspaceIsLoggedOnce(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n", "p/b.go": "package p\n"})
	asked := 0
	h := hook{tools: stubTools{vetOut: printfLine, onModule: func() error { asked++; return errors.New("go env GOWORK: boom") }}}
	ev := edit(root, "a.go")
	ev.Edits = append(ev.Edits, model.EditedFile{Path: filepath.Join(root, "p", "b.go"), ByDiff: true})
	if d := mustHandle(t, h, ev, model.HookEnv{DataDir: t.TempDir()}); len(d.Context) != 1 {
		t.Errorf("handle(unknown workspace) = %q, want the vet finding", d.Context)
	}
	lines := 0
	for _, r := range logs() {
		if r["step"] == "go.work" {
			lines++
		}
	}
	if asked != 1 || lines != 1 {
		t.Errorf("handle(two packages) asked %d times and logged %d go.work lines, want 1 and 1", asked, lines)
	}
}

// TestRunEndedInTheWorkspaceQuestionQueuesTheEditedFiles: the run ends while the go.work question
// is open; the edited files are queued for the next run, not lost.
func TestRunEndedInTheWorkspaceQuestionQueuesTheEditedFiles(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	data := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h := hook{tools: stubTools{onModule: func() error { cancel(); return context.Canceled }}}
	if _, err := h.handle(ctx, edit(root, "a.go"), model.HookEnv{DataDir: data}); err != nil {
		t.Fatal(err)
	}
	_, queue := h.statePaths(data, root)
	want := []string{filepath.Join(root, "a.go")}
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, want) {
		t.Errorf("queue after the run = %v, %v; want %v", left, err, want)
	}
}

// toldOnce runs the hook twice on one edit with one data folder: the first run says want (nothing
// when empty), the second nothing.
func toldOnce(t *testing.T, h hook, root, rel, data, want string) {
	t.Helper()
	env := model.HookEnv{DataDir: data}
	var first []string
	if want != "" {
		first = []string{want}
	}
	for _, wanted := range [][]string{first, nil} {
		d := mustHandle(t, h, edit(root, rel), env)
		if diff := cmp.Diff(wanted, d.Context); diff != "" {
			t.Errorf("handle context (-want +got):\n%s", diff)
		}
	}
}

// TestPackageStoppedByAnotherIsTold: the package of the edited file was not checked since one that it
// imports does not build. The outputs are those of go 1.27.5; {root} is the module's folder.
func TestPackageStoppedByAnotherIsTold(t *testing.T) {
	const told = "Not checked (a package it imports does not build): sub"
	for _, tc := range []struct{ name, stderr, want string }{
		{"a compile error there", "# example.com/m/dep\ndep/dep.go:3:23: cannot use \"x\" (untyped string constant) as int value in return statement\n", told},
		{"excluded there", "package example.com/m/sub\n\timports example.com/m/exc: build constraints exclude all Go files in {root}/exc\n", told},
		{"two packages there", "sub/a.go:3:8: found packages two (a.go) and other (b.go) in {root}/two\n", told},
		{"its own error", "# example.com/m/sub\nvet: sub/a.go:3:23: cannot use \"x\" (untyped string constant) as int value in return statement\n", ""},
		{"its own error, on Windows", "# example.com/m/sub\nvet.exe: sub/a.go:3:6: expected 'IDENT', found '{'\n", ""},
		{"both", "# example.com/m/dep\ndep/dep.go:3:23: undefined: x\n# example.com/m/sub\nsub/a.go:3:1: undefined: y\n", ""},
		{"its own error behind //line", "# example.com/m/sub\nvet: ./other/x.go:10: undefined: y\n", ""},
		{"one of its own tests behind //line", "# example.com/m/sub\n# [example.com/m/sub]\nvet: ./other/x.go:10: undefined: y\n", ""},
		{"one of its external tests behind //line", "# example.com/m/sub_test\n# [example.com/m/sub_test]\nvet: ./other/x.go:10: undefined: y\n", ""},
		{"one in the package <its path>_test", "# example.com/m/sub_test\nsub_test/x.go:3:12: undefined: y\n", told},
		{"its own error behind //line of a file that is no Go", "# example.com/m/sub\nvet: other/gen.y:10: undefined: y\n", ""},
		{"a //line there that names a file that is no Go", "# example.com/m/dep\ndep/gen.y:12: syntax error: unexpected {, expected )\n", told},
		{"a //line there that names its folder", "# example.com/m/dep\nsub/x.go:10: undefined: y\n", told},
		{"one there, compiled for its tests", "# example.com/m/dep [example.com/m/sub.test]\ndep/dep.go:3:23: undefined: x\n", told},
		{"two packages in its folder", "found packages m (a.go) and other (b.go) in {root}/sub\n", ""},
		{"an import cycle", "package example.com/m/sub\n\timports example.com/m/b from a.go\n\timports example.com/m/sub from b.go: import cycle not allowed\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"sub/a.go": "package m\n"})
			stderr := strings.ReplaceAll(tc.stderr, "{root}/", root+string(filepath.Separator))
			toldOnce(t, hook{tools: stubTools{vetStderr: stderr, vetCode: 1}}, root, "sub/a.go", t.TempDir(), tc.want)
		})
	}
}

// TestFailedAnalyzerIsTold: go vet goes on without an analyzer that fails, whose object then says why.
func TestFailedAnalyzerIsTold(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	out := `{"example.com/m": {"printf": {"error": "boom"}, "copylocks": {"error": "failed prerequisites: printf"}, "nilfunc": [{"posn": "a.go:1:1", "message": "in a"}]}}`
	toldOnce(t, hook{tools: stubTools{vetOut: out}}, root, "a.go", t.TempDir(),
		header+"\na.go:1: in a\nNot checked (an analyzer of go vet failed): . (copylocks, printf)")
	if !hasRecord(logs(), map[string]any{"tool": "vet", "outcome": "checked", "analyzers_failed": "copylocks: failed prerequisites: printf; printf: boom"}) {
		t.Errorf("log = %v, want the analyzers' errors", logs())
	}
}

// TestMissingGofmtIsTold: a Go without gofmt still vets.
func TestMissingGofmtIsTold(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	tools := stubTools{gofmtErr: fmt.Errorf("%w in /go/bin", errNoGofmt), vetOut: vetJSON("a.go:1:1")}
	d := mustHandle(t, hook{tools: tools}, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
	want := "Not checked (formatting: no gofmt in this Go's GOROOT/bin, install it there): a.go"
	if len(d.Context) != 1 || !strings.HasPrefix(d.Context[0], header+"\na.go:1: ") || !strings.HasSuffix(d.Context[0], "\n"+want) {
		t.Errorf("handle = %q, want the vet finding and %q", d.Context, want)
	}
	toldOnce(t, hook{tools: stubTools{gofmtErr: errNoGofmt, vetOut: "{}"}}, root, "a.go", t.TempDir(), want)
	if _, err := (goTools{}).gofmt(t.Context(), t.TempDir(), filepath.Join(root, "a.go")); !errors.Is(err, errNoGofmt) {
		t.Errorf("gofmt(a GOROOT without one) = %v, want errNoGofmt", err)
	}
}

// TestEachExcludedFileIsTold: one file that this host does not build says nothing about the next.
func TestEachExcludedFileIsTold(t *testing.T) {
	root, data := module(t, map[string]string{"b.go": "package m\n", "c.go": "package m\n"}), t.TempDir()
	h := hook{tools: stubTools{vetOut: "{}", left: []string{"b.go", "c.go"}}}
	toldOnce(t, h, root, "b.go", data, "Not checked (go vet: not in this host's build): b.go")
	toldOnce(t, h, root, "c.go", data, "Not checked (go vet: not in this host's build): c.go")
}

// TestUnknownBuildIsVetted: without an answer to what the build leaves out, go vet runs on every folder.
func TestUnknownBuildIsVetted(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	toldOnce(t, hook{tools: stubTools{vetOut: vetJSON("a.go:1:1"), leftErr: errFailed}}, root, "a.go", t.TempDir(), header+"\na.go:1: fmt.Printf format %d has arg \"x\" of wrong type string")
	if !hasRecord(logs(), map[string]any{"tool": "go list", "outcome": "error"}) {
		t.Errorf("log = %v, want the failed go list", logs())
	}
}

// TestFailedVetIsTold: a go vet, go list or go env that fails for another reason than code that
// does not load or parse left the package unchecked.
func TestFailedVetIsTold(t *testing.T) {
	broke := func(context.Context, string) error { return fmt.Errorf("%w: go vet exit 1", errFailed) }
	for _, tc := range []struct {
		name  string
		tools stubTools
	}{
		{"vet does not run", stubTools{onVet: broke}},
		{"vet fails on the machine", stubTools{vetStderr: "go: creating work dir: stat /x: permission denied\n", vetCode: 1}},
		{"vet output not decodable", stubTools{vetOut: "nonsense"}},
		{"vet cannot reach a server", stubTools{vetStderr: "go: dial tcp 127.0.0.1:8080: connect: connection refused\n", vetCode: 1}},
		{"a number that is no line", stubTools{vetStderr: "# example.com/m\nvet: exit status 2:12: no\n", vetCode: 1}},
		{"go.mod cannot be read", stubTools{vetStderr: "go: open /m/go.mod: permission denied\n", vetCode: 1}},
		{"list fails on the machine", stubTools{listErr: &loadError{stderr: "go: creating work dir: permission denied\n"}}},
		{"list does not run", stubTools{listErr: fmt.Errorf("%w: package folder outside the module", errFailed)}},
		{"go env fails", stubTools{rootErr: fmt.Errorf("%w: go env GOROOT: go: unknown flag", errFailed)}},
		// A trace of a crashed tool names .go files too, but none as a diagnostic does.
		{"vet panics", stubTools{vetStderr: "panic: runtime error: index out of range\n\ngoroutine 1 [running]:\nmain.main()\n\t/usr/lib/go/src/cmd/vet/main.go:12 +0x1d\n", vetCode: 1}},
		{"vet dies of a fatal error", stubTools{vetStderr: "fatal error: runtime: out of memory\n\t/usr/lib/go/src/runtime/panic.go:1023 +0x5c\n", vetCode: 1}},
		{"list panics", stubTools{listErr: &loadError{stderr: "panic: boom\n\t/usr/lib/go/src/cmd/go/main.go:12\n"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			root := module(t, map[string]string{"a.go": "package m\n"})
			toldOnce(t, hook{tools: tc.tools}, root, "a.go", t.TempDir(), "Not checked (go vet failed): .")
			if !hasRecord(logs(), map[string]any{"outcome": "error"}) {
				t.Errorf("log = %v, want an error record", logs())
			}
		})
	}
}

// TestCompileErrorStaysSilent: code that does not load or parse is left to the agent, which sees
// it from its own edits; so is a file gofmt cannot read.
func TestCompileErrorStaysSilent(t *testing.T) {
	outputs := []string{
		"# example.com/m\nvet: ./a.go:3:2: undefined: x\n",
		// a //line names the file it was made from, with or without a column
		"# example.com/m\nvet: ./gen.y:12: undefined: x\n",
		"# example.com/m\nvet.exe: C:\\src\\gen.y:12:25: undefined: x\n",
		"gen.y:12: expected 'IDENT', found 5\n",
		"package example.com/m\n\tgen.y:12: use of internal package cmd/internal/obj not allowed\n",
		"go.mod:3: unknown directive: requir\n",
		"go.work:2: unknown directive: us\n",
		"go: errors parsing go.mod:\n",
		"found packages m (a.go) and n (b.go) in /m\n",
		"no Go files in /m\n",
		"no non-test Go files in /m\n",
		"build constraints exclude all Go files in /m\n",
		"package x/y is not in std (/goroot/src/x/y)\n",
		"import cycle not allowed\n",
		"case-insensitive import collision: \"a\" and \"A\"\n",
	}
	cases := map[string]stubTools{
		"gofmt":  {gofmtErr: fmt.Errorf("%w: gofmt: a.go:3:1: expected declaration", errFailed), vetOut: "{}"},
		"go env": {rootErr: fmt.Errorf("%w: go env GOROOT: go: errors parsing go.mod:", errFailed)},
	}
	for _, out := range outputs {
		cases["vet "+out] = stubTools{vetStderr: out, vetCode: 1}
		cases["list "+out] = stubTools{listErr: &loadError{stderr: out}}
	}
	for name, tools := range cases {
		t.Run(name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n"})
			own := func(out string) string { return strings.ReplaceAll(out, " in /m\n", " in "+root+"\n") }
			tools.vetStderr = own(tools.vetStderr)
			if le, ok := tools.listErr.(*loadError); ok {
				tools.listErr = &loadError{stderr: own(le.stderr)}
			}
			toldOnce(t, hook{tools: tools}, root, "a.go", t.TempDir(), "")
		})
	}
}

// TestUnusableLockIsTold: without the module's lock nothing is checked.
func TestUnusableLockIsTold(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(t *testing.T, lock string)
	}{
		{"the state folder is a file", func(t *testing.T, lock string) {
			if err := os.WriteFile(filepath.Dir(lock), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"the lock file is a folder", func(t *testing.T, lock string) {
			if err := os.MkdirAll(lock, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n"})
			data := t.TempDir()
			lock, _ := hook{}.statePaths(data, root)
			tc.block(t, lock)
			var calls []string
			toldOnce(t, hook{tools: stubTools{calls: &calls}}, root, "a.go", data, "Not checked (lock unusable): .")
			if len(calls) != 0 {
				t.Errorf("tool calls = %v, want none without the lock", calls)
			}
		})
	}
}

// heldLock takes the lock of root's module in data, as a running check would, and returns the
// module's queue file.
func heldLock(t *testing.T, data, root string) (queue string) {
	t.Helper()
	lock, queue := hook{}.statePaths(data, root)
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		t.Fatal(err)
	}
	release, got, err := projlock.Acquire(t.Context(), lock)
	if err != nil || !got {
		t.Fatalf("Acquire(%s) = %v, %v", lock, got, err)
	}
	t.Cleanup(release)
	return queue
}

// TestUnwritableQueueIsTold: behind a busy lock, a file that cannot be queued is checked by no run.
func TestUnwritableQueueIsTold(t *testing.T) {
	for _, tc := range []struct {
		name string
		h    hook
		want string
	}{
		{"the wait is over", hook{wait: 10 * time.Millisecond}, "Not checked (queue not writable): ."},
		{"the deadline ended the wait", hook{total: 300 * time.Millisecond}, "Not checked (time): ."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n"})
			data := t.TempDir()
			if err := os.MkdirAll(heldLock(t, data, root), 0o700); err != nil {
				t.Fatal(err)
			}
			toldOnce(t, tc.h, root, "a.go", data, tc.want)
		})
	}
}

// TestBusyLockStaysSilent: queued files are checked by the run that holds the lock or the next one.
func TestBusyLockStaysSilent(t *testing.T) {
	root := module(t, map[string]string{"a.go": "package m\n"})
	data := t.TempDir()
	queue := heldLock(t, data, root)
	toldOnce(t, hook{wait: 10 * time.Millisecond}, root, "a.go", data, "")
	want := []string{filepath.Join(root, "a.go")}
	if left, err := projlock.Drain(t.Context(), queue); err != nil || !slices.Equal(left, want) {
		t.Errorf("queue = %v, %v; want %v", left, err, want)
	}
}
