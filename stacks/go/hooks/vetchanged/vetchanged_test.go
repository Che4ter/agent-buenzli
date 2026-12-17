package vetchanged

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/modcache"
)

// stubTools answers the toolchain calls from fields; vetOut is the JSON of go vet -json.
type stubTools struct {
	rootErr     error
	unformatted bool
	vetOut      string
	vetStderr   string // go vet's stderr; with vetCode the run of a package that does not load
	vetCode     int
	vetBlocks   bool                                       // vet waits for ctx to end, then times out
	onVet       func(ctx context.Context, ip string) error // called first by vet; an error is vet's
	calls       *[]string
}

func (s stubTools) note(call string) {
	if s.calls != nil {
		*s.calls = append(*s.calls, call)
	}
}

func (s stubTools) goroot(context.Context, string) (string, error) {
	s.note("goroot")
	return "/goroot", s.rootErr
}

func (s stubTools) gofmt(_ context.Context, _, file string) (bool, error) {
	s.note("gofmt " + filepath.Base(file))
	return s.unformatted, nil
}

func (s stubTools) importPath(_ context.Context, mod, dir string) (string, error) {
	return "example.com/m/" + filepath.ToSlash(relTo(mod, dir)), nil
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
	room := b.Len(header) + 2*b.Len(line) + b.Len("\n(NN more not shown)") - 1
	got := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: room})
	if want := header + line + "\n(2 more not shown)"; len(got.Context) != 1 || got.Context[0] != want {
		t.Errorf("handle(room for 2 of 3 without the count) = %q, want %q", got.Context, want)
	}
}

func TestToolchainAndMissingGoAreLoggedSkips(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		reason string
	}{
		{"toolchain", fmt.Errorf("%w: go.mod requires go >= 1.99", errToolchain), "toolchain not available"},
		{"no go", errNoGo, "no go binary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := logLines(t)
			root := module(t, map[string]string{"a.go": "package m\n"})
			h := hook{tools: stubTools{rootErr: tc.err, vetOut: printfLine}}
			d, err := h.handle(t.Context(), edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
			if err != nil || len(d.Context) != 0 {
				t.Errorf("handle = %q, %v, want silence", d.Context, err)
			}
			if recs := logs(); !hasRecord(recs, map[string]any{"outcome": "skipped", "reason": tc.reason}) {
				t.Errorf("log = %v, want a skipped record with reason %q", recs, tc.reason)
			}
		})
	}
}

func TestUndecodableVetOutputLogsTheDecodeKind(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetOut: "a.go:1:1: not json\n"}}
	if d := mustHandle(t, h, edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()}); len(d.Context) != 0 {
		t.Errorf("handle = %q, want silence", d.Context)
	}
	if recs := logs(); !hasRecord(recs, map[string]any{"tool": "vet", "outcome": "error", "error": "decode"}) {
		t.Errorf("log = %v, want a vet error record of kind decode", recs)
	}
}

func TestDeadlineEndsTheRunSilently(t *testing.T) {
	logs := logLines(t)
	root := module(t, map[string]string{"a.go": "package m\n"})
	h := hook{tools: stubTools{vetBlocks: true}, total: 200 * time.Millisecond}
	t0 := time.Now()
	d, err := h.handle(t.Context(), edit(root, "a.go"), model.HookEnv{DataDir: t.TempDir()})
	if err != nil || len(d.Context) != 0 {
		t.Errorf("handle = %q, %v, want silence", d.Context, err)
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
	want := []string{"goroot", "gofmt a.go", "gofmt b.go", "vet example.com/m/.", "vet example.com/m/b"}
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
	want := []string{"goroot", "gofmt a.go", "vet example.com/m/.", "gofmt b.go", "vet example.com/m/b"}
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
		// blockB makes the vet of package b wait for the deadline.
		blockB bool
		want   []string // calls
	}{
		// b.go is queued during the check of a.go, then the deadline is within the margin: not drained.
		{"queued near the deadline stays", time.Hour, false, []string{"goroot", "gofmt a.go", "vet example.com/m/."}},
		// b.go is drained, then its check runs into the deadline: queued again.
		{"drained then cut off is queued again", time.Millisecond, true,
			[]string{"goroot", "gofmt a.go", "vet example.com/m/.", "gofmt b.go", "vet example.com/m/b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": "package m\n", "b/b.go": "package b\n"})
			data := t.TempDir()
			queue := queuePathAt(t, hook{}, data, root)
			bPath := filepath.Join(root, "b", "b.go")
			onVet := func(ctx context.Context, ip string) error {
				if ip != "example.com/m/b" {
					return projlock.Enqueue(t.Context(), queue, bPath)
				}
				if tc.blockB {
					<-ctx.Done()
					return errTimeout
				}
				return nil
			}
			var calls []string
			h := hook{tools: stubTools{calls: &calls, onVet: onVet}, margin: tc.margin, total: 500 * time.Millisecond}
			if _, err := h.handle(t.Context(), edit(root, "a.go"), model.HookEnv{DataDir: data}); err != nil {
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

func TestInModuleMapsSymlinkResolvedPaths(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "x.go")
	tests := []struct{ name, file, want string }{
		{"relative", "a.go", filepath.Join(link, "a.go")},
		{"absolute under the module", filepath.Join(link, "a.go"), filepath.Join(link, "a.go")},
		{"absolute under the resolved folder", filepath.Join(resolved, "b", "a.go"), filepath.Join(link, "b", "a.go")},
		{"outside", other, other},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := inModule(link, tc.file); got != tc.want {
				t.Errorf("inModule(%q, %q) = %q, want %q", link, tc.file, got, tc.want)
			}
		})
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
	if unseen := reported.Open(env.DataDir, "s1", "").Unseen(t.Context(), []reported.Key{modcache.Key(root)}); len(unseen) != 0 {
		t.Errorf("modcache.Key(root) unseen after the notice, want it recorded (the key staticcheck_commit shares)")
	}
	want := map[string]any{"tool": "vet", "outcome": "skipped", "reason": "modules_missing",
		"detail": "a.go:9:2: module lookup disabled by GOPROXY=off"}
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
	if unseen := reported.Open(env.DataDir, "s1", "").Unseen(t.Context(), []reported.Key{modcache.Key(root)}); len(unseen) != 0 {
		t.Errorf("modcache.Key(resolved root) unseen after a notice through the symlink, want it recorded")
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
	if out := h.checkModule(ctx, &projlock.PutBack{}, data, root, files); len(out) != 0 {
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
	h := hook{tools: stubTools{rootErr: errTimeout}, total: time.Nanosecond}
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
	if d := mustHandle(t, h, ev, model.HookEnv{DataDir: data}); len(d.Context) != 0 {
		t.Errorf("handle(ten modules past the deadline) = %q, want silence", d.Context)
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
