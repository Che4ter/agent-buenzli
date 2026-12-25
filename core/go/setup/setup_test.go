package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

func items(list ...map[string]any) map[string]any {
	raw := make([]any, len(list))
	for i, m := range list {
		raw[i] = m
	}
	return map[string]any{"setup_items": raw}
}

func it(id, detect string, extra map[string]any) map[string]any {
	m := map[string]any{"id": id, "stack": strings.SplitN(id, ".", 2)[0], "detect": detect, "scope": "project",
		"optional": false, "requires": []any{}, "message": "Message of " + id + ".", "fix": "Fix " + id + ".", "options": map[string]any{}}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func missing(context.Context, Probe) (Result, error) { return Result{Missing: true}, nil }
func present(context.Context, Probe) (Result, error) { return Result{}, nil }

func event(root string) model.Event {
	return model.Event{Kind: "session_start", Harness: "claude", Start: root, Cwd: root, Root: root, Source: "startup"}
}

func env(opts map[string]any, dataDir string) model.HookEnv {
	return model.HookEnv{PluginRoot: "/p/hooks", DataDir: dataDir, Options: model.NewOptions(opts), Budget: model.Budget{Unit: "utf16", Max: 10000}}
}

func text(t *testing.T, d model.Decision) string {
	t.Helper()
	if len(d.Context) != 1 {
		t.Fatalf("got %v, want one context", d.Context)
	}
	return d.Context[0]
}

// quotedRoot is root as the printed commands quote it: for the POSIX shell of Claude Code on Windows
// (Git Bash) the backslashes are forward slashes (quote.go), so the expected text goes through the
// same quoting, not through the raw path.
func quotedRoot(root string) string { return newShell(runtime.GOOS, "claude").quote(root) }

func TestRenderOneLinePerItem(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	root := t.TempDir()
	opts := items(
		it("core.a", "t.missing", map[string]any{"message": "Line one.\nLine two with {root}.", "fix": "run {buenzli} now"}),
		it("core.b", "t.missing", map[string]any{"scope": "machine", "optional": true}),
	)
	got := text(t, handled(t)(o.handle(t.Context(), event(root), env(opts, "/data dir"))))
	lines := strings.Split(got, "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d lines, want 5:\n%s", len(lines), got)
	}
	if !strings.HasPrefix(lines[0], "agent-buenzli setup check for "+root+": 1 missing, 1 optional. Ask the user before each item") {
		t.Errorf("intro: %q", lines[0])
	}
	want1 := "1. Line one. Line two with " + quotedRoot(root) + ". Fix: run '/p/bin/buenzli' now Decline: '/p/bin/buenzli' setup decline core.a --root " + quotedRoot(root) + " --data-dir '/data dir'"
	if lines[1] != want1 {
		t.Errorf("item 1:\n%q\nwant\n%q", lines[1], want1)
	}
	if lines[2] != "Optional:" || lines[3] != "- Message of core.b. Fix: Fix core.b. Decline: '/p/bin/buenzli' setup decline core.b --data-dir '/data dir'" {
		t.Errorf("optional: %q %q", lines[2], lines[3])
	}
	if lines[4] != "Silence this check: BUENZLI_SETUP_CHECK=off, or an empty file .claude/buenzli-setup-check-off." {
		t.Errorf("outro: %q", lines[4])
	}
}

func TestRenderNoDataDirDeclinesIntoTheProject(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	root := t.TempDir()
	got := text(t, handled(t)(o.handle(t.Context(), event(root), env(items(it("core.a", "t.missing", nil)), ""))))
	want := " Decline: '/p/bin/buenzli' setup decline core.a --root " + quotedRoot(root) + " --project-dir " + quotedRoot(root)
	if !strings.Contains(got, want) || strings.Contains(got, "not available") || strings.Contains(got, "--data-dir") {
		t.Errorf("got %s\nwant it to contain %s", got, want)
	}
}

// A decline written without a data folder is read back by a session that has one, and by one
// that has none; another project does not see it.
func TestFallbackDeclineHonouredByLaterSessions(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	root := t.TempDir()
	opts := items(it("core.a", "t.missing", nil))
	if got := text(t, handled(t)(o.handle(t.Context(), event(root), env(opts, "")))); !strings.Contains(got, "core.a") {
		t.Fatalf("not listed before the decline: %s", got)
	}
	if added, err := DeclineFallback(root, "core.a", root, ""); !added || err != nil {
		t.Fatalf("decline: %v %v", added, err)
	}
	for _, data := range []string{"", t.TempDir()} {
		if d := handled(t)(o.handle(t.Context(), event(root), env(opts, data))); len(d.Context) != 0 {
			t.Errorf("data %q: still listed: %v", data, d.Context)
		}
	}
	if got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, "")))); !strings.Contains(got, "core.a") {
		t.Errorf("another project lost the item: %s", got)
	}
}

func TestNoMissingNoOutput(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.present": present}}
	d := handled(t)(o.handle(t.Context(), event(t.TempDir()), env(items(it("core.a", "t.present", nil)), t.TempDir())))
	if len(d.Context) != 0 {
		t.Errorf("got %v", d.Context)
	}
	if d := handled(t)(o.handle(t.Context(), event(t.TempDir()), env(map[string]any{}, ""))); len(d.Context) != 0 {
		t.Errorf("no items: %v", d.Context)
	}
}

func TestVarsAndUnknownPlaceholder(t *testing.T) {
	log := logTo(t)
	o := Options{Detectors: map[string]Detector{"t.vars": func(context.Context, Probe) (Result, error) {
		return Result{Missing: true, Vars: map[string]string{"v": "1.2\n3", "hidden": "x"}}, nil
	}}}
	opts := items(it("core.a", "t.vars", map[string]any{"message": "v={v} h={hidden} u={nope}",
		"options": map[string]any{"vars": []any{"v"}}}))
	got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, "/d"))))
	if !strings.Contains(got, "v=1.2 3 h={hidden} u={nope}") {
		t.Errorf("got %s", got)
	}
	if !strings.Contains(readLog(t, log), "unknown placeholder") {
		t.Errorf("not logged")
	}
}

func TestRequiresHidesDependent(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing, "t.present": present}}
	run := func(first string, requires ...any) string {
		opts := items(
			it("core.base", first, nil),
			it("core.dep", "t.missing", map[string]any{"requires": requires}),
		)
		return handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, t.TempDir()))).Context[0]
	}
	if got := run("t.missing", "core.base"); strings.Contains(got, "core.dep") || !strings.Contains(got, "1 missing") {
		t.Errorf("dependent shown while base missing:\n%s", got)
	}
	if got := run("t.present", "core.base"); !strings.Contains(got, "setup decline core.dep") {
		t.Errorf("dependent hidden although base present:\n%s", got)
	}
	// a required id that names no item (filtered out by harness) counts as satisfied
	if got := run("t.missing", "core.gone"); !strings.Contains(got, "setup decline core.dep") {
		t.Errorf("unknown required id must count as satisfied:\n%s", got)
	}
}

func TestRequiresDeclinedAndErrorBlock(t *testing.T) {
	logTo(t)
	o := Options{Detectors: map[string]Detector{"t.missing": missing, "t.error": func(context.Context, Probe) (Result, error) {
		return Result{}, errors.New("boom")
	}}}
	data := t.TempDir()
	root := t.TempDir()
	if _, err := Decline(data, "core.base", root, ""); err != nil {
		t.Fatal(err)
	}
	opts := items(it("core.base", "t.missing", nil), it("core.dep", "t.missing", map[string]any{"requires": []any{"core.base"}}))
	if d := handled(t)(o.handle(t.Context(), event(root), env(opts, data))); len(d.Context) != 0 {
		t.Errorf("declined base must hide the dependent: %v", d.Context)
	}
	opts = items(it("core.base", "t.error", nil), it("core.dep", "t.missing", map[string]any{"requires": []any{"core.base"}}))
	if d := handled(t)(o.handle(t.Context(), event(root), env(opts, data))); len(d.Context) != 0 {
		t.Errorf("an errored base is unknown: %v", d.Context)
	}
}

func TestDetectorErrorSkipsItemLogged(t *testing.T) {
	log := logTo(t)
	o := Options{Detectors: map[string]Detector{"t.missing": missing,
		"t.error": func(context.Context, Probe) (Result, error) { return Result{}, errors.New("boom") },
		"t.panic": func(context.Context, Probe) (Result, error) { panic("x") }}}
	opts := items(it("core.a", "t.error", nil), it("core.p", "t.panic", nil), it("core.b", "t.missing", nil), it("core.c", "t.unknown", nil))
	got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, "/d"))))
	if !strings.Contains(got, "1 missing") || !strings.Contains(got, "setup decline core.b") || strings.Contains(got, "core.a") {
		t.Errorf("got %s", got)
	}
	l := readLog(t, log)
	for _, id := range []string{"core.a", "core.p", "core.c"} {
		if !strings.Contains(l, `"item":"`+id+`"`) {
			t.Errorf("no log line for %s: %s", id, l)
		}
	}
	if !strings.Contains(l, `"outcome":"skipped"`) || !strings.Contains(l, `"error":"other"`) || !strings.Contains(l, `"error":"panic"`) {
		t.Errorf("log %s", l)
	}
}

func TestMalformedItemSkippedLogged(t *testing.T) {
	log := logTo(t)
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	opts := items(it("core.a", "t.missing", nil), it("BAD", "t.missing", nil), map[string]any{"id": "core.z"})
	got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, "/d"))))
	if !strings.Contains(got, "1 missing") || !strings.Contains(readLog(t, log), "malformed setup item") {
		t.Errorf("got %s / %s", got, readLog(t, log))
	}
}

func TestSharedDeadline(t *testing.T) {
	log := logTo(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) }) // the blocked detectors return when the test ends, none left behind
	block := func(context.Context, Probe) (Result, error) {
		<-release
		return Result{Missing: true}, nil
	}
	o := Options{Deadline: 50 * time.Millisecond, Detectors: map[string]Detector{"t.missing": missing, "t.block": block}}
	opts := items(it("core.s1", "t.block", nil), it("core.s2", "t.block", nil), it("core.ok", "t.missing", nil))
	start := time.Now()
	d := handled(t)(Handler(o)(t.Context(), event(t.TempDir()), env(opts, "/d")))
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Errorf("took %v", took)
	}
	got := text(t, d)
	if !strings.Contains(got, "1 missing") || !strings.Contains(got, "core.ok") || strings.Contains(got, "core.s1") {
		t.Errorf("got %s", got)
	}
	if l := readLog(t, log); !strings.Contains(l, "core.s1") || !strings.Contains(l, "core.s2") || !strings.Contains(l, `"error":"timeout"`) {
		t.Errorf("log %s", l)
	}
}

func TestStackAbsentNotRun(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	opts := items(it("elixir.a", "t.missing", nil), it("core.b", "t.missing", nil))
	e := env(opts, "/d")
	e.Stacks = []string{}
	got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), e)))
	if strings.Contains(got, "elixir.a") {
		t.Errorf("an absent stack's item shown: %s", got)
	}
	e.Stacks = []string{"elixir"}
	if got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), e))); !strings.Contains(got, "elixir.a") {
		t.Errorf("present stack's item not shown: %s", got)
	}
}

func TestStackRootOptOut(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	top := t.TempDir()
	sub := filepath.Join(top, "backend")
	other := filepath.Join(top, "other")
	for _, d := range []string{filepath.Join(sub, ".claude"), other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sub, OptOutFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	opts := items(it("core.a", "t.missing", nil))
	e := env(opts, "/d")
	e.Stacks = []string{"elixir"}
	e.StackRoots = map[string]string{"elixir": sub}
	if d := handled(t)(o.handle(t.Context(), event(top), e)); len(d.Context) != 0 {
		t.Errorf("opt-out at the stack root ignored: %v", d.Context)
	}
	// the file at the stack root only: a stack root elsewhere does not see it
	e.StackRoots = map[string]string{"elixir": other}
	if d := handled(t)(o.handle(t.Context(), event(top), e)); len(d.Context) != 1 {
		t.Errorf("opt-out must not leak to other roots")
	}
	// at the Git root
	if err := os.MkdirAll(filepath.Join(top, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(top, OptOutFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if d := handled(t)(o.handle(t.Context(), event(top), e)); len(d.Context) != 0 {
		t.Errorf("opt-out at the Git root ignored")
	}
	t.Setenv("BUENZLI_SETUP_CHECK", "off")
	if err := os.Remove(filepath.Join(top, OptOutFile)); err != nil {
		t.Fatal(err)
	}
	if d := handled(t)(o.handle(t.Context(), event(top), e)); len(d.Context) != 0 {
		t.Errorf("env opt-out ignored")
	}
	t.Setenv("BUENZLI_SETUP_CHECK", "OFF")
	if d := handled(t)(o.handle(t.Context(), event(top), e)); len(d.Context) != 1 {
		t.Errorf("only exactly off silences")
	}
}

func TestDeclinedItemHidden(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	data, root := t.TempDir(), t.TempDir()
	if _, err := Decline(data, "core.a", root, ""); err != nil {
		t.Fatal(err)
	}
	opts := items(it("core.a", "t.missing", nil), it("core.b", "t.missing", nil))
	got := text(t, handled(t)(o.handle(t.Context(), event(root), env(opts, data))))
	if strings.Contains(got, "core.a") || !strings.Contains(got, "core.b") {
		t.Errorf("got %s", got)
	}
	// another root is not declined
	if got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, data)))); !strings.Contains(got, "core.a") {
		t.Errorf("decline leaked to another root: %s", got)
	}
}

func TestExplainReportsStatuses(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing, "t.present": present,
		"t.error": func(context.Context, Probe) (Result, error) { return Result{}, errors.New("x") }}}
	data, root := t.TempDir(), t.TempDir()
	_, _ = Decline(data, "core.d", root, "")
	opts := items(it("core.m", "t.missing", nil), it("core.p", "t.present", nil), it("core.d", "t.missing", nil),
		it("core.e", "t.error", nil), it("core.r", "t.missing", map[string]any{"requires": []any{"core.m"}}),
		it("elixir.x", "t.missing", nil))
	e := env(opts, data)
	e.Stacks = []string{}
	e.Explain = explain.New()
	d := handled(t)(o.handle(t.Context(), event(root), e))
	if len(d.Context) != 0 {
		t.Errorf("explain must not act: %v", d)
	}
	rep := e.Explain.String()
	for _, want := range []string{"core.m: missing", "core.p: present", "core.d: declined", "core.e: skipped (other)",
		"core.r: not run (requires core.m)", "elixir.x: not run (stack elixir absent)", "decision: send the setup check (1 missing"} {
		if !strings.Contains(rep, want) {
			t.Errorf("report lacks %q:\n%s", want, rep)
		}
	}
}

func TestQuotePosix(t *testing.T) {
	for _, harness := range []model.Harness{model.Claude, model.Codex} {
		s := newShell("linux", harness)
		if got := s.quote("/a b/it's"); got != `'/a b/it'\''s'` {
			t.Errorf("%s: %s", harness, got)
		}
		if got := s.command("/opt/agent/plugins/my plugin's", "/ignored"); got != `'/opt/agent/plugins/my plugin'\''s/bin/buenzli'` {
			t.Errorf("%s: %s", harness, got)
		}
	}
	if got := newShell("darwin", "codex").command("/x y", "/z"); got != `'/x y/bin/buenzli'` {
		t.Errorf("darwin codex: %s", got)
	}
}

func TestQuoteWindowsCodex(t *testing.T) {
	s := newShell("windows", "codex")
	if got := s.quote(`C:\Work\a b\it's`); got != `'C:\Work\a b\it''s'` {
		t.Errorf("quote: %s", got)
	}
	if got := s.quote("a\u2018b\u2019c\u201ad\u201be'f"); got != "'a\u2018\u2018b\u2019\u2019c\u201a\u201ad\u201b\u201be''f'" {
		t.Errorf("curly quotes: %s", got)
	}
	if got := s.command(`C:\ignored`, `C:\Program Files\agent\buenzli.exe`); got != `& 'C:\Program Files\agent\buenzli.exe'` {
		t.Errorf("command: %s", got)
	}
	// Claude Code on Windows runs Git Bash: POSIX quotes, forward slashes
	c := newShell("windows", "claude")
	if got := c.command(`C:\Work\a b\plugin's`, `C:\x.exe`); got != `'C:/Work/a b/plugin'\''s/bin/buenzli'` {
		t.Errorf("claude: %s", got)
	}
	if got := c.quote(`D:\proj x`); got != `'D:/proj x'` {
		t.Errorf("claude quote: %s", got)
	}
}

func TestProjectItemOutsideAProjectNotRun(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	opts := items(it("core.proj", "t.missing", nil), it("core.mach", "t.missing", map[string]any{"scope": "machine"}),
		it("elixir.x", "t.missing", nil))
	ev := event("/some/folder")
	ev.Root = "" // no Git root
	e := env(opts, "/d")
	e.Stacks = []string{"elixir"}
	got := text(t, handled(t)(o.handle(t.Context(), ev, e)))
	if strings.Contains(got, "core.proj") || !strings.Contains(got, "core.mach") || !strings.Contains(got, "1 missing") {
		t.Errorf("got %s", got)
	}
	// a stack's own root makes its project item applicable
	e.StackRoots = map[string]string{"elixir": "/some/folder/app"}
	got = text(t, handled(t)(o.handle(t.Context(), ev, e)))
	if !strings.Contains(got, "setup decline elixir.x --root '/some/folder/app'") || strings.Contains(got, "core.proj") {
		t.Errorf("got %s", got)
	}
	e.Explain = explain.New()
	_ = handled(t)(o.handle(t.Context(), ev, e))
	if !strings.Contains(e.Explain.String(), "core.proj: not run (no project)") {
		t.Errorf("explain: %s", e.Explain.String())
	}
}

func TestEmptyFixLeavesTheFixSegmentOut(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), env(items(it("core.a", "t.missing", map[string]any{"fix": ""})), "/d"))))
	if strings.Contains(got, "Fix:") || strings.Contains(got, "  ") || !strings.Contains(got, "Message of core.a. Decline: ") {
		t.Errorf("got %s", got)
	}
}

func TestNoBinaryPathNamesBuenzliPlainlyInDecline(t *testing.T) {
	o := Options{exePath: func() string { return "" }, goos: "windows", Detectors: map[string]Detector{"t.missing": missing}}
	ev := event(t.TempDir())
	ev.Harness = "codex"
	e := env(items(it("core.a", "t.missing", nil)), "/d")
	e.PluginRoot = ""
	got := text(t, handled(t)(Handler(o)(t.Context(), ev, e)))
	if strings.Contains(got, "& ''") || !strings.Contains(got, "Decline: buenzli setup decline core.a --root ") || strings.Contains(got, "not available") || strings.Contains(got, "  ") {
		t.Errorf("got %s", got)
	}
}

func TestPlaceholderAndMalformedLogShape(t *testing.T) {
	log := logTo(t)
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	opts := items(it("core.a", "t.missing", map[string]any{"message": "x {nope}"}), it("BAD", "t.missing", nil))
	_ = handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, "/d")))
	l := readLog(t, log)
	if !strings.Contains(l, `"outcome":"unknown_placeholder"`) || !strings.Contains(l, `"error":"malformed setup item"`) {
		t.Errorf("log %s", l)
	}
}

func TestBuenzliPlaceholderWithoutBinaryIsTheWord(t *testing.T) {
	o := Options{exePath: func() string { return "" }, Detectors: map[string]Detector{"t.missing": missing}}
	e := env(items(it("core.a", "t.missing", map[string]any{"fix": "Run {buenzli} fetch-rules --init."})), "/d")
	e.PluginRoot = ""
	got := text(t, handled(t)(Handler(o)(t.Context(), event(t.TempDir()), e)))
	if !strings.Contains(got, "Fix: Run buenzli fetch-rules --init.") {
		t.Errorf("got %s", got)
	}
}

func TestRenderNoBinaryIsTheWordStructurally(t *testing.T) {
	detectors := map[string]Detector{"t.missing": missing}
	for _, c := range []struct {
		goos    string
		harness model.Harness
	}{{"linux", model.Claude}, {"windows", model.Codex}} {
		t.Run(c.goos+"/"+string(c.harness), func(t *testing.T) {
			o := Options{exePath: func() string { return "" }, goos: c.goos, Detectors: detectors}
			ev := event(t.TempDir())
			ev.Harness = c.harness
			e := env(items(it("core.a", "t.missing", map[string]any{"fix": "Run {buenzli} fetch-rules --init."})), "/d")
			e.PluginRoot = ""
			got := text(t, handled(t)(Handler(o)(t.Context(), ev, e)))
			if !strings.Contains(got, "Fix: Run buenzli fetch-rules --init.") || !strings.Contains(got, "Decline: buenzli setup decline core.a --root ") ||
				strings.Contains(got, "''") || strings.Contains(got, "not available") {
				t.Errorf("%s/%s: %s", c.goos, c.harness, got)
			}
		})
	}
}

func TestExpandBraceEscape(t *testing.T) {
	log := logTo(t)
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	e := env(items(it("core.a", "t.missing", map[string]any{
		"fix": "Add {{:pkg, \"~> 1\"}} to {root}; keep {{buenzli}} and }}.",
	})), "/d")
	got := text(t, handled(t)(o.handle(t.Context(), event(t.TempDir()), e)))
	if !strings.Contains(got, `Add {:pkg, "~> 1"} to `) || !strings.Contains(got, "keep {buenzli} and }") {
		t.Errorf("got %s", got)
	}
	if l := readLog(t, log); strings.Contains(l, "unknown_placeholder") {
		t.Errorf("log %s", l)
	}
}

func TestExpandBraceEscapeSameInTextAndVar(t *testing.T) {
	const raw = "a {{x}} }} {{buenzli}} {root}"
	e := evaluated{it: item{Options: model.NewOptions(map[string]any{"vars": []any{"v"}})}, res: Result{Vars: map[string]string{"v": raw}}}
	asText := expand(hooklog.Logger{}, raw, e, "/bin/b", "/r")
	asVar := expand(hooklog.Logger{}, "{v}", e, "/bin/b", "/r")
	if asText != asVar || asText != "a {x} } {buenzli} /r" {
		t.Errorf("text %q var %q", asText, asVar)
	}
}

// TestRequiresCycleOffersNeither: two items that require each other are both "requires" and
// neither is offered; the in-progress memo entry is what marks the cycle.
func TestRequiresCycleOffersNeither(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	opts := items(
		it("core.a", "t.missing", map[string]any{"requires": []any{"core.b"}}),
		it("core.b", "t.missing", map[string]any{"requires": []any{"core.a"}}),
		it("core.c", "t.missing", nil),
	)
	e := env(opts, t.TempDir())
	e.Explain = explain.New()
	_ = handled(t)(o.handle(t.Context(), event(t.TempDir()), e))
	rep := e.Explain.String()
	for _, want := range []string{"core.a: not run (requires core.b)", "core.b: not run (requires core.a)", "core.c: missing"} {
		if !strings.Contains(rep, want) {
			t.Errorf("report lacks %q:\n%s", want, rep)
		}
	}
	d := handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, t.TempDir())))
	if got := text(t, d); strings.Contains(got, "core.a") || strings.Contains(got, "core.b") || !strings.Contains(got, "core.c") {
		t.Errorf("a cycle is offered:\n%s", got)
	}
}

// TestMemoIsOncePerRun: detectors of one run share Probe.Memo's answer, computed once; the next run computes
// it anew, and a detector called outside a run computes it every time.
func TestMemoIsOncePerRun(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	d := func(_ context.Context, p Probe) (Result, error) {
		v, err := p.Memo("t.shared", func() (any, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			return true, nil
		})
		return Result{Missing: v.(bool)}, err
	}
	o := Options{Detectors: map[string]Detector{"t.memo": d}}
	opts := items(it("core.a", "t.memo", nil), it("core.b", "t.memo", nil), it("core.c", "t.memo", nil))
	_ = handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, t.TempDir())))
	if calls != 1 {
		t.Fatalf("calls in one run = %d, want 1", calls)
	}
	_ = handled(t)(o.handle(t.Context(), event(t.TempDir()), env(opts, t.TempDir())))
	if calls != 2 {
		t.Fatalf("calls after a second run = %d, want 2", calls)
	}
	_, _ = d(t.Context(), Probe{})
	_, _ = d(t.Context(), Probe{})
	if calls != 4 {
		t.Fatalf("calls outside a run = %d, want 4", calls)
	}
}

// handled is the decision of a handler call; a handler error fails the test.
func handled(t *testing.T) func(model.Decision, error) model.Decision {
	t.Helper()
	return func(d model.Decision, err error) model.Decision {
		t.Helper()
		if err != nil {
			t.Fatalf("handler error: %v", err)
		}
		return d
	}
}

// The core items' detectors are built in: found without stack detectors, and a stack detector of a
// core name does not replace one (Options.Detectors is the stacks' seam).
func TestCoreDetectorsAreBuiltIn(t *testing.T) {
	o := Options{Detectors: map[string]Detector{"core.rtk": missing}}
	for name := range coreDetectors {
		d, ok := o.detector(name)
		if !ok || d == nil {
			t.Errorf("%s: no detector", name)
		}
	}
	d, _ := o.detector("core.rtk")
	if reflect.ValueOf(d).Pointer() != reflect.ValueOf(Detector(detectRtk)).Pointer() {
		t.Error("a stack detector replaced the built-in core.rtk")
	}
	if _, ok := o.detector("elixir.package"); ok {
		t.Error("a stack detector is found without being wired")
	}
}

func TestValidID(t *testing.T) {
	for _, c := range []struct {
		id   string
		want bool
	}{
		{"core.docs", true},
		{"elixir.mix_dep", true},
		{"core", false},
		{"Core.docs", false},
		{"core.Docs", false},
		{"core.docs.x", false},
		{"", false},
	} {
		t.Run(c.id, func(t *testing.T) {
			if got := ValidID(c.id); got != c.want {
				t.Errorf("got ValidID(%q) %v, want %v", c.id, got, c.want)
			}
		})
	}
}
