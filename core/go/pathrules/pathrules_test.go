package pathrules

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/google/go-cmp/cmp"
)

// newProject writes a demo project with a glob table and rules, and a hook log; it returns the root
// (resolved) and the log path.
func newProject(t *testing.T, table any, rules map[string]string) (root, logPath string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(base, "demo_app")
	folder := filepath.Join(root, ".claude", "rules")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	switch v := table.(type) {
	case nil:
	case string:
		write(t, filepath.Join(folder, Table), v)
	default:
		data, _ := json.Marshal(v)
		write(t, filepath.Join(folder, Table), string(data))
	}
	for name, text := range rules {
		write(t, filepath.Join(folder, name), text)
	}
	logPath = filepath.Join(base, "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	return root, logPath
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func logged(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func event(root, session string, rels ...string) model.Event {
	ev := model.Event{Kind: "post_edit", Harness: "codex", Cwd: root, Start: root, Root: root, SessionID: session}
	for _, r := range rels {
		ev.Edits = append(ev.Edits, model.EditedFile{Path: filepath.Join(root, r), ByDiff: true})
	}
	return ev
}

func env(data string, options map[string]any) model.HookEnv {
	if options == nil {
		options = map[string]any{}
	}
	return model.HookEnv{PluginRoot: "/tmp/plugin/hooks", DataDir: data, Options: model.NewOptions(options)}
}

func handle(t *testing.T, ev model.Event, e model.HookEnv) []string {
	t.Helper()
	return handled(t)(Handle(context.Background(), ev, e)).Context
}

func TestMatchedSortedByNameNotTableOrder(t *testing.T) {
	root, _ := newProject(t, map[string]any{"zeta.md": []string{"lib/**"}, "Beta.md": []string{"test/**"},
		"alpha.md": []string{"lib/demo_app/**"}}, nil)
	// Go's encoding/json writes the keys sorted: write the table by hand to keep zeta first
	write(t, filepath.Join(root, ".claude", "rules", Table),
		`{"zeta.md": ["lib/**"], "Beta.md": ["test/**"], "alpha.md": ["lib/demo_app/**"]}`)
	got := Matched(context.Background(), root, []string{"lib/demo_app/a.ex"})
	if diff := cmp.Diff([]string{"alpha.md", "zeta.md"}, got); diff != "" {
		t.Errorf("Matched(a.ex) mismatch (-want +got):\n%s", diff)
	}
	// bytewise: upper case before lower case, in any locale
	got = Matched(context.Background(), root, []string{"lib/demo_app/a.ex", "test/a_test.exs"})
	if diff := cmp.Diff([]string{"Beta.md", "alpha.md", "zeta.md"}, got); diff != "" {
		t.Errorf("Matched(a.ex, a_test.exs) mismatch (-want +got):\n%s", diff)
	}
	if got := Matched(context.Background(), root, []string{"priv/x.sql"}); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestMatchedSkippedKeysAreLoggedInTableOrder(t *testing.T) {
	root, logPath := newProject(t, nil, nil)
	write(t, filepath.Join(root, ".claude", "rules", Table), `{"b..md": ["**"], "ok.md": ["**"], "list.md": "lib/**", "ok.md": ["lib/**"], ".md": ["**"], "ü.md": ["**"], "x.md": [1, "lib/**"]}`)
	got := Matched(context.Background(), root, []string{"lib/a.ex"})
	if diff := cmp.Diff([]string{"ok.md", "x.md", "ü.md"}, got); diff != "" {
		t.Errorf("Matched(skipped keys) mismatch (-want +got):\n%s", diff)
	}
	recs := logged(t, logPath)
	if len(recs) != 1 || recs[0]["outcome"] != "skipped_keys" || recs[0]["hook"] != "path_rules" {
		t.Fatalf("logged records = %v, want one skipped_keys record of path_rules", recs)
	}
	if diff := cmp.Diff([]any{"b..md", "list.md", ".md"}, recs[0]["keys"]); diff != "" {
		t.Errorf("skipped keys mismatch (-want +got):\n%s", diff)
	}
}

func TestMalformedTableIsNoMatchLoggedOncePerCall(t *testing.T) {
	for _, table := range []string{"{not json", `["a.md"]`, `"x"`, "null", `{"a.md": ["**"]} trailing`, `{"a.md": ["**"]`, "\xff"} {
		t.Run(fmt.Sprintf("%q", table), func(t *testing.T) {
			root, logPath := newProject(t, table, map[string]string{"a.md": "A"})
			if got := Matched(context.Background(), root, []string{"lib/a.ex"}); len(got) != 0 {
				t.Errorf("%q: matched %v", table, got)
			}
			if ctx := handle(t, event(root, "s1", "lib/a.ex"), env(t.TempDir(), nil)); len(ctx) != 0 {
				t.Errorf("%q: sent %v", table, ctx)
			}
			bad := 0
			for _, r := range logged(t, logPath) {
				if r["outcome"] == "no_table" {
					bad++
				}
			}
			if bad != 2 {
				t.Errorf("%q: %d no_table lines for two calls", table, bad)
			}
		})
	}
	root, _ := newProject(t, nil, map[string]string{"a.md": "A"}) // no table at all
	if got := Matched(context.Background(), root, []string{"lib/a.ex"}); len(got) != 0 {
		t.Errorf("no table: %v", got)
	}
}

func TestHandleOnlyAnswersPostEditWithEdits(t *testing.T) {
	root, _ := newProject(t, map[string]any{"a.md": []string{"**"}}, map[string]string{"a.md": "A"})
	data := t.TempDir()
	ev := event(root, "s1", "lib/a.ex")
	ev.Kind = "post_shell"
	if got := handle(t, ev, env(data, nil)); len(got) != 0 {
		t.Errorf("post_shell: %v", got)
	}
	if got := handle(t, event(root, "s1"), env(data, nil)); len(got) != 0 {
		t.Errorf("no edits: %v", got)
	}
	outside := event(root, "s1")
	outside.Edits = []model.EditedFile{{Path: filepath.Join(filepath.Dir(root), "elsewhere.ex")}}
	if got := handle(t, outside, env(data, nil)); len(got) != 0 {
		t.Errorf("outside the root: %v", got)
	}
}

func TestStateFileIsPrivateAndAtomic(t *testing.T) {
	root, _ := newProject(t, map[string]any{"a.md": []string{"lib/**"}}, map[string]string{"a.md": "RULE A"})
	data := t.TempDir()
	handle(t, event(root, "s1", "lib/x.ex"), env(data, nil))
	folder := filepath.Join(data, "path-rules")
	files, err := os.ReadDir(folder)
	if err != nil || len(files) != 1 || filepath.Ext(files[0].Name()) != ".json" {
		t.Fatalf("state folder: %v %v", files, err)
	}
	if files[0].Name() != StateName(root, "s1") {
		t.Errorf("state name %s, want %s", files[0].Name(), StateName(root, "s1"))
	}
	if runtime.GOOS != "windows" { // Windows has no POSIX modes (the state sits under the user's profile ACL)
		if info, _ := files[0].Info(); info.Mode().Perm() != 0o600 {
			t.Errorf("state file mode %v", info.Mode().Perm())
		}
		if info, _ := os.Stat(folder); info.Mode().Perm() != 0o700 {
			t.Errorf("state folder mode %v", info.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(data)
	if len(entries) != 1 || entries[0].Name() != "path-rules" {
		t.Errorf("data dir holds %v", entries)
	}
	raw, _ := os.ReadFile(filepath.Join(folder, files[0].Name()))
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	sent, _ := doc["sent"].(map[string]any)
	if _, ok := sent["a.md"]; doc["root"] != pycompat.Path(root) || doc["session_id"] != "s1" || len(sent) != 1 || !ok {
		t.Errorf("state %v, want sent exactly {a.md}", doc)
	}
}

func TestCorruptStateResendsAndRepairs(t *testing.T) {
	root, _ := newProject(t, map[string]any{"a.md": []string{"lib/**"}}, map[string]string{"a.md": "RULE A"})
	data := t.TempDir()
	handle(t, event(root, "s1", "lib/x.ex"), env(data, nil))
	write(t, filepath.Join(data, "path-rules", StateName(root, "s1")), "{broken")
	if got := handle(t, event(root, "s1", "lib/x.ex"), env(data, nil)); len(got) != 1 || !strings.Contains(got[0], "RULE A") {
		t.Errorf("after corruption: %v", got)
	}
	if got := handle(t, event(root, "s1", "lib/x.ex"), env(data, nil)); len(got) != 0 {
		t.Errorf("after repair: %v", got)
	}
	// a state that is valid JSON of the wrong shape counts as empty too
	for _, shape := range []string{`[]`, `"x"`, `{"sent": []}`, `{"sent": {"a.md": 5}}`} {
		t.Run(shape, func(t *testing.T) {
			write(t, filepath.Join(data, "path-rules", StateName(root, "s1")), shape)
			if got := handle(t, event(root, "s1", "lib/x.ex"), env(data, nil)); len(got) != 1 {
				t.Errorf("state %s: %v", shape, got)
			}
		})
	}
}

func TestTwoWritersInterleavedKeepAValidState(t *testing.T) {
	root := t.TempDir()
	data := t.TempDir()
	first, second := newState(data, root, "s1"), newState(data, root, "s1")
	if len(first.sent()) != 0 || len(second.sent()) != 0 {
		t.Fatal("fresh state is not empty")
	}
	first.add(context.Background(), map[string]string{"a.md": strings.Repeat("1", 64)})
	second.add(context.Background(), map[string]string{"b.md": strings.Repeat("2", 64)})
	want := map[string]string{"a.md": strings.Repeat("1", 64), "b.md": strings.Repeat("2", 64)}
	got := first.sent()
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("sent() after two writers mismatch (-want +got):\n%s", diff)
	}
}

func TestStateNeedsADataDirAndASession(t *testing.T) {
	root, _ := newProject(t, map[string]any{"a.md": []string{"lib/**"}}, map[string]string{"a.md": "RULE A"})
	for i := 0; i < 2; i++ {
		if got := handle(t, event(root, "s1", "lib/x.ex"), env("", nil)); len(got) != 1 {
			t.Errorf("no data dir, call %d: %v", i, got)
		}
		if got := handle(t, event(root, "", "lib/x.ex"), env(t.TempDir(), nil)); len(got) != 1 {
			t.Errorf("no session, call %d: %v", i, got)
		}
	}
}

func TestStateNameIsTheHashOfTheJSONArray(t *testing.T) {
	// the file name of 0.4.0 (sha256 of the JSON array [root, session_id])
	for _, c := range []struct{ root, session, want string }{
		{"/tmp/demo_app", "abc123", "81b0c4fcdb22ea16f6ee159f72bc0d447ce1fbaf6a9915550227f0727683dcb1"},
		{"/tmp/démo ä/ö app", "s\"1\\x\n", "a6c64a1462b326e228b7255c53f545db0b645610082d86aad7626f3f7a13bdc3"},
		{"/tmp/\U0001F600/x", "thr_123", "88e2632577f5128d472f1625112cad48068e18878bc3b2dbc7bf9135744a51ca"},
		{"/tmp/a\x7fb\x01", "é", "c5c390c0619f5fe7714c6a46941e3ec26f84789524a08ca8da13ecb5d92e3c70"},
		{"/tmp//demo_app/", "abc123", "81b0c4fcdb22ea16f6ee159f72bc0d447ce1fbaf6a9915550227f0727683dcb1"}, // str(Path) normalises
	} {
		t.Run(c.root+" "+c.session, func(t *testing.T) {
			if got := StateName(c.root, c.session); got != c.want+".json" {
				t.Errorf("StateName(%q, %q) = %s, want %s.json", c.root, c.session, got, c.want)
			}
		})
	}
}

func TestBudgetOption(t *testing.T) {
	big := json.Number("99999999999999999999")
	for _, c := range []struct {
		name string
		v    any
		want int
	}{
		{"missing", nil, DefaultBudget},
		{"zero", json.Number("0"), 0},
		{"1000", json.Number("1000"), 1000},
		{"negative", json.Number("-1"), DefaultBudget},
		{"float", json.Number("1.5"), DefaultBudget},
		{"float zero fraction", json.Number("1000.0"), DefaultBudget},
		{"exponent", json.Number("1e3"), DefaultBudget},
		{"bool", true, DefaultBudget},
		{"string", "100", DefaultBudget},
		{"huge", big, int(^uint(0) >> 1)},
		{"huge negative", json.Number("-99999999999999999999"), DefaultBudget},
		{"go int", 5, 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			options := map[string]any{}
			if c.v != nil {
				options["budget_chars"] = c.v
			}
			if got := readOptions(model.NewOptions(options)).budgetChars; got != c.want {
				t.Errorf("%s: budget = %d, want %d", c.name, got, c.want)
			}
		})
	}
}

func TestBudgetCountsCodePointsAndTheSeparator(t *testing.T) {
	r := &room{budget: 10}
	if !r.take("1234567890") || r.take("x") {
		t.Error("a block that fills the budget fits, the next does not")
	}
	r = &room{budget: 12}
	firstFits := r.take("12345")
	secondFits := r.take("abcde")
	if !firstFits || !secondFits || r.used != 12 { // 5 + 2 + 5
		t.Errorf("the separator counts: used %d", r.used)
	}
	r = &room{budget: 3}
	if !r.take("ä😀x") { // 3 characters, 3 + 4 + 1 bytes
		t.Error("budget counts characters, not bytes")
	}
}

func TestExactlyMaxRuleBytesIsRead(t *testing.T) {
	root, logPath := newProject(t, map[string]any{"fits.md": []string{"**"}, "over.md": []string{"**"}}, nil)
	rules := filepath.Join(root, ".claude", "rules")
	write(t, filepath.Join(rules, "fits.md"), strings.Repeat("x", MaxRuleBytes))
	write(t, filepath.Join(rules, "over.md"), strings.Repeat("x", MaxRuleBytes+1))
	got := handle(t, event(root, "", "lib/a.ex"), env("", map[string]any{"budget_chars": json.Number("5000000")}))
	if len(got) != 1 || !strings.Contains(got[0], "(.claude/rules/fits.md)") {
		t.Fatalf("got %d blocks", len(got))
	}
	found := false
	for _, r := range logged(t, logPath) {
		if r["outcome"] == "unreadable_rule" && r["rule"] == "over.md" && r["error"] == "too large" {
			found = true
		}
	}
	if !found {
		t.Error("the oversized rule is not logged")
	}
}

func TestInvalidUTF8RuleIsReplaced(t *testing.T) {
	// expected texts: each invalid subpart becomes one U+FFFD
	for _, c := range []struct {
		in   string
		want string
	}{
		{"a\xe2\x82b", "a�b"},
		{"\xff", "�"},
		{"\xed\xa0\x80", "���"},
		{"\xf0\x9f\x98", "�"},
		{"\xc0\x80", "��"},
		{"\xe2(\xa1", "�(�"},
		{"\xf4\x90\x80\x80", "����"},
		{"ok\xe2\x82", "ok�"},
		{"fine ä😀", "fine ä😀"},
	} {
		t.Run(fmt.Sprintf("%q", c.in), func(t *testing.T) {
			if got := pycompat.DecodeReplace([]byte(c.in)); got != c.want {
				t.Errorf("pycompat.DecodeReplace(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestRootReachedThroughSymlink(t *testing.T) {
	real, _ := newProject(t, map[string]any{"a.md": []string{"lib/**"}}, map[string]string{"a.md": "RULE A"})
	link := filepath.Join(filepath.Dir(real), "linked_root")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	// the harness names the root by the link, the edit by its real path
	ev := event(link, "")
	ev.Edits = []model.EditedFile{{Path: filepath.Join(real, "lib", "x.ex")}}
	if got := handle(t, ev, env("", nil)); len(got) != 1 || !strings.Contains(got[0], "RULE A") {
		t.Errorf("root by link: %v", got)
	}
	// and the other way round: the root by its real path, the edit through the link
	ev = event(real, "")
	ev.Edits = []model.EditedFile{{Path: filepath.Join(link, "lib", "x.ex")}}
	if got := handle(t, ev, env("", nil)); len(got) != 1 || !strings.Contains(got[0], "RULE A") {
		t.Errorf("edit by link: %v", got)
	}
}

func TestSymlinkOutOfRulesDirSkipped(t *testing.T) {
	root, logPath := newProject(t, map[string]any{"linked.md": []string{"**"}, "inside.md": []string{"**"}, "alias.md": []string{"**"}},
		map[string]string{"inside.md": "INSIDE TEXT"})
	rules := filepath.Join(root, ".claude", "rules")
	outside := filepath.Join(filepath.Dir(root), "outside.md")
	write(t, outside, "OUTSIDE TEXT")
	if err := os.Symlink(outside, filepath.Join(rules, "linked.md")); err != nil {
		t.Skip("no symlinks:", err)
	}
	if err := os.Symlink(filepath.Join(rules, "inside.md"), filepath.Join(rules, "alias.md")); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(handle(t, event(root, "", "lib/a.ex"), env("", nil)), "\n")
	if strings.Contains(text, "OUTSIDE TEXT") || strings.Count(text, "INSIDE TEXT") != 2 {
		t.Errorf("text %q", text)
	}
	for _, r := range logged(t, logPath) {
		if r["outcome"] == "unreadable_rule" && r["rule"] == "linked.md" {
			return
		}
	}
	t.Error("the linked rule is not logged")
}

func TestPyPathAndRelative(t *testing.T) {
	for in, want := range map[string]string{"/a//b/": "/a/b", "/a/./b": "/a/b", "": ".", ".": ".", "a/../b": "a/../b", "/": "/"} {
		t.Run(in, func(t *testing.T) {
			if got := pycompat.Path(in); got != want {
				t.Errorf("pycompat.Path(%q) = %q, want %q", in, got, want)
			}
		})
	}
	for _, c := range []struct {
		path, base, want string
		ok               bool
	}{
		{"/p/lib/a.ex", "/p", "lib/a.ex", true},
		{"/p", "/p", ".", true},
		{"/px/lib", "/p", "", false},
		{"/q/lib", "/p", "", false},
		{"/p//lib/./a.ex", "/p/", "lib/a.ex", true},
	} {
		t.Run(c.path+" "+c.base, func(t *testing.T) {
			got, ok := relative(c.path, c.base)
			if got != c.want || ok != c.ok {
				t.Errorf("relative(%q, %q) = %q, %v", c.path, c.base, got, ok)
			}
		})
	}
}

func TestRoomHonoursTheHarnessUnitAlongsideBudgetChars(t *testing.T) {
	r := &room{budget: 100000, harness: model.Budget{Unit: "bytes", Max: 50}, harnessRoom: 11}
	if !r.take("12345") || r.take("abcde") { // 5, then 5 + 2 + 5 > 11
		t.Error("the harness room caps what budget_chars would allow")
	}
	r = &room{budget: 100000, harness: model.Budget{Unit: "utf16", Max: 50}, harnessRoom: 4}
	if !r.take("😀😀") || r.take("x") { // 4 UTF-16 units fill it
		t.Error("utf16 unit")
	}
	r = &room{budget: 100000, harnessRoom: 0}
	if !r.take("anything") {
		t.Error("no harness cap means Room is ignored")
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

// TestStructureFirst: a matched core-structure.md goes out before every other rule file, the
// project's own included; the rest keep their order (own files, then generated, each bytewise).
func TestStructureFirst(t *testing.T) {
	root, _ := newProject(t, map[string]any{
		"go-api.md": []string{"**/*.go"}, "core-structure.md": []string{"**"}, "go-errors.md": []string{"**/*.go"},
	}, map[string]string{
		"go-api.md":         generatedRule("**/*.go", strings.Repeat("a", 20000)),
		"core-structure.md": generatedRule("**", "# Structure\n\n- STRUCT-01 one folder per concern."),
		"go-errors.md":      generatedRule("**/*.go", strings.Repeat("e", 4000)),
	})
	writeRule(t, root, "mine.md", own("paths: lib/**", "Own rule."))
	rel := "lib/x.go"
	want := []string{"core-structure.md", "mine.md", "go-api.md", "go-errors.md"}
	if diff := cmp.Diff(want, Matched(context.Background(), root, []string{rel})); diff != "" {
		t.Errorf("Matched(%s) mismatch (-want +got):\n%s", rel, diff)
	}
	blocks := handle(t, event(root, "", rel), env("", nil))
	var sent []string
	for _, b := range blocks {
		if name, _, ok := strings.Cut(strings.TrimPrefix(b, "Path-scoped rule (.claude/rules/"), ")"); ok && strings.HasPrefix(b, "Path-scoped rule") {
			sent = append(sent, name)
		}
	}
	if diff := cmp.Diff([]string{"core-structure.md", "mine.md", "go-api.md"}, sent); diff != "" {
		t.Errorf("Handle(%s) sent mismatch (-want +got):\n%s", rel, diff)
	}
	if last := blocks[len(blocks)-1]; last != "Read .claude/rules/go-errors.md before the next edit." {
		t.Errorf("Handle(%s) last block = %.80q, want the line naming go-errors.md", rel, last)
	}
}
