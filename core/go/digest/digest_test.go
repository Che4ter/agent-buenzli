package digest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/google/go-cmp/cmp"
)

// sandbox clears the digest variables, points the instruction log at a file of its own and keeps
// git from looking above the sandbox. It returns the (symlink-resolved) sandbox folder.
func sandbox(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUENZLI_DIGEST", "")
	t.Setenv("BUENZLI_PROJECT_ROOT", "")
	t.Setenv("BUENZLI_INSTRUCTIONS_LOG", filepath.Join(base, "instructions.log"))
	t.Setenv("GIT_CEILING_DIRECTORIES", base)
	return base
}

func write(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func names(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = filepath.Base(p)
	}
	return out
}

func event(start, root string) model.Event {
	return model.Event{Kind: "subagent_start", Harness: "codex", Cwd: start, Start: start, Root: root, SessionID: "s1", AgentID: "child"}
}

func coreEnv(markers ...string) model.HookEnv {
	list := []any{}
	for _, m := range markers {
		list = append(list, m)
	}
	return model.HookEnv{Options: model.NewOptions(map[string]any{"bundle_markers": list})}
}

func text(t *testing.T, d model.Decision) string {
	t.Helper()
	if len(d.Block) != 0 {
		t.Fatalf("block = %v", d.Block)
	}
	return strings.Join(d.Context, "\n\n")
}

func logRecords(t *testing.T) []string {
	t.Helper()
	data, _ := os.ReadFile(os.Getenv("BUENZLI_INSTRUCTIONS_LOG"))
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestTextsAreByteEqualTo040(t *testing.T) {
	if preamble != "Read the project's CLAUDE.md or AGENTS.md and matching path-scoped rules before editing. Project-specific rules take precedence over the upstream Bünzli guidance." {
		t.Error("preamble changed")
	}
	if notLoaded != "Bünzli did not load a rule digest. " {
		t.Error("notLoaded changed")
	}
	if overrideGuidance != "Check that BUENZLI_DIGEST names a readable file, or unset it to use project discovery." {
		t.Error("overrideGuidance changed")
	}
	want := "Start Claude Code in the intended worktree (BUENZLI_PROJECT_ROOT applies only outside any Git repository), or set BUENZLI_DIGEST for the session."
	if got := worktreeGuidance("claude"); got != want {
		t.Errorf("worktree guidance = %q", got)
	}
	if got := worktreeGuidance("other"); !strings.HasPrefix(got, "Start other in the intended worktree") {
		t.Errorf("unknown harness: %q", got)
	}
}

func TestStackDigestsSortedBytewise(t *testing.T) {
	base := sandbox(t)
	rules := filepath.Join(base, "mixed", ".claude", "rules")
	for _, n := range []string{"a-digest.md", "B-digest.md", "digest.md", "zz-digest.md", "testing.md", "é-digest.md", "Z-digest.md"} {
		write(t, filepath.Join(rules, n), n+"\n")
	}
	got := names(Select(t.Context(), filepath.Join(base, "mixed"), ""))
	want := []string{"B-digest.md", "Z-digest.md", "a-digest.md", "digest.md", "zz-digest.md", "é-digest.md"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("names(Select(t.Context(), mixed folder)) mismatch (-want +got):\n%s", diff)
	}
}

func TestHiddenFileAndDanglingLinkAreNoDigest(t *testing.T) {
	base := sandbox(t)
	rules := filepath.Join(base, "proj", ".claude", "rules")
	write(t, filepath.Join(rules, ".old-digest.md"), "HIDDEN\n")
	write(t, filepath.Join(rules, "digest.md"), "VISIBLE\n")
	if err := os.Symlink(filepath.Join(base, "missing.md"), filepath.Join(rules, "gone-digest.md")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	// a folder named like a digest is no digest either
	if err := os.Mkdir(filepath.Join(rules, "dir-digest.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := names(Select(t.Context(), filepath.Join(base, "proj"), ""))
	if diff := cmp.Diff([]string{"digest.md"}, got); diff != "" {
		t.Errorf("names(Select(t.Context(), proj)) mismatch (-want +got):\n%s", diff)
	}
	write(t, filepath.Join(base, "hidden-only", ".claude", "rules", ".digest.md"), "HIDDEN\n")
	if got := Select(t.Context(), filepath.Join(base, "hidden-only"), ""); len(got) != 0 {
		t.Errorf("hidden-only: %v", got)
	}
}

func TestOverrideWinsAndMissingOverrideIsEmpty(t *testing.T) {
	base := sandbox(t)
	write(t, filepath.Join(base, "proj", ".claude", "rules", "digest.md"), "PROJECT\n")
	explicit := write(t, filepath.Join(base, "explicit.md"), "EXPLICIT\n")
	t.Setenv("BUENZLI_DIGEST", explicit)
	got := Select(t.Context(), filepath.Join(base, "proj"), "")
	if diff := cmp.Diff([]string{pycompat.Path(explicit)}, got); diff != "" {
		t.Errorf("Select(t.Context(), proj, explicit folder) mismatch (-want +got):\n%s", diff)
	}
	// a start folder that no longer exists still gets the explicit digest
	out := text(t, handled(t)(Handle(context.Background(), event(filepath.Join(base, "deleted-worktree"), ""), coreEnv("mix.exs"))))
	if !strings.Contains(out, "EXPLICIT") || strings.Contains(out, "PROJECT") {
		t.Errorf("out = %q", out)
	}
	t.Setenv("BUENZLI_DIGEST", filepath.Join(base, "missing.md"))
	if got := Select(t.Context(), filepath.Join(base, "proj"), ""); len(got) != 0 {
		t.Errorf("missing override selected %v", got)
	}
	// ~ in the override is the home folder
	t.Setenv("HOME", base)
	t.Setenv("BUENZLI_DIGEST", "~/explicit.md")
	got = Select(t.Context(), filepath.Join(base, "proj"), "")
	if diff := cmp.Diff([]string{pycompat.Path(explicit)}, got); diff != "" {
		t.Errorf("Select(t.Context(), proj, tilde folder) mismatch (-want +got):\n%s", diff)
	}
}

func TestWorktreeFallbackOnlyWithoutDigest(t *testing.T) {
	base := sandbox(t)
	main := filepath.Join(base, "main")
	wt := filepath.Join(main, ".worktrees", "branch-a", ".claude", "rules")
	write(t, filepath.Join(wt, "digest.md"), "FROM WORKTREE\n")
	write(t, filepath.Join(wt, "android-digest.md"), "WORKTREE ANDROID\n")
	write(t, filepath.Join(main, ".worktrees", ".hidden", ".claude", "rules", "digest.md"), "HIDDEN WORKTREE\n")
	got := names(Select(t.Context(), main, ""))
	if diff := cmp.Diff([]string{"android-digest.md", "digest.md"}, got); diff != "" {
		t.Errorf("names(Select(t.Context(), main)) mismatch (-want +got):\n%s", diff)
	}
	write(t, filepath.Join(main, ".claude", "rules", "digest.md"), "OWN CWD\n")
	got = Select(t.Context(), main, "")
	if diff := cmp.Diff([]string{filepath.Join(main, ".claude", "rules", "digest.md")}, got); diff != "" {
		t.Errorf("Select(t.Context(), main, own folder) mismatch (-want +got):\n%s", diff)
	}
	// the older layout .claude/worktrees/* is a fallback too
	old := filepath.Join(base, "old-layout")
	write(t, filepath.Join(old, ".claude", "worktrees", "b", ".claude", "rules", "digest.md"), "OLD LAYOUT\n")
	got = Select(t.Context(), old, "")
	if diff := cmp.Diff([]string{filepath.Join(old, ".claude", "worktrees", "b", ".claude", "rules", "digest.md")}, got); diff != "" {
		t.Errorf("Select(t.Context(), old, old layout) mismatch (-want +got):\n%s", diff)
	}
}

func TestNewestWorktreeWithoutDigestSkippedAndTiesByPathBytewise(t *testing.T) {
	base := sandbox(t)
	wt := filepath.Join(base, "wt")
	rules := func(n string) string { return filepath.Join(wt, ".worktrees", n, ".claude", "rules") }
	write(t, filepath.Join(rules("older"), "digest.md"), "OLDER DIGEST\n")
	write(t, filepath.Join(rules("middle"), "digest.md"), "MIDDLE DIGEST\n")
	write(t, filepath.Join(rules("newest"), "other.md"), "not a digest\n")
	for n, sec := range map[string]int64{"older": 978307200, "middle": 994000000, "newest": 1009843200} {
		tm := time.Unix(sec, 0)
		if err := os.Chtimes(rules(n), tm, tm); err != nil {
			t.Fatal(err)
		}
	}
	got := Select(t.Context(), wt, "")
	if diff := cmp.Diff([]string{filepath.Join(rules("middle"), "digest.md")}, got); diff != "" {
		t.Errorf("Select(t.Context(), wt, middle folder) mismatch (-want +got):\n%s", diff)
	}
	// equal mtimes: the path decides, bytewise ("B" < "a")
	tie := filepath.Join(base, "tie")
	for _, n := range []string{"a", "B", "c"} {
		write(t, filepath.Join(tie, ".worktrees", n, ".claude", "rules", "digest.md"), n+"\n")
		tm := time.Unix(1000000000, 0)
		if err := os.Chtimes(filepath.Join(tie, ".worktrees", n, ".claude", "rules"), tm, tm); err != nil {
			t.Fatal(err)
		}
	}
	got = Select(t.Context(), tie, "")
	if diff := cmp.Diff([]string{filepath.Join(tie, ".worktrees", "B", ".claude", "rules", "digest.md")}, got); diff != "" {
		t.Errorf("Select(t.Context(), tie, tie) mismatch (-want +got):\n%s", diff)
	}
}

func TestWalkStopsAtRoot(t *testing.T) {
	base := sandbox(t)
	repo := filepath.Join(base, "outer", "repo")
	sub := filepath.Join(repo, "sub", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	got := walk(sub, repo)
	if diff := cmp.Diff([]string{sub, filepath.Join(repo, "sub"), repo}, got); diff != "" {
		t.Errorf("walk(sub, repo) mismatch (-want +got):\n%s", diff)
	}
	got = walk(sub, "")
	if diff := cmp.Diff([]string{sub}, got); diff != "" {
		t.Errorf("walk(sub, outside Git) mismatch (-want +got):\n%s", diff)
	}
	got = walk(repo, repo)
	if diff := cmp.Diff([]string{repo}, got); diff != "" {
		t.Errorf("walk(repo, repo) mismatch (-want +got):\n%s", diff)
	}
	got = walk(sub, filepath.Join(base, "elsewhere"))
	if diff := cmp.Diff([]string{sub}, got); diff != "" {
		t.Errorf("walk(sub, elsewhere) mismatch (-want +got):\n%s", diff)
	}
	write(t, filepath.Join(base, "outer", ".claude", "rules", "digest.md"), "ABOVE THE REPO\n")
	write(t, filepath.Join(repo, ".claude", "rules", "digest.md"), "TOPLEVEL\n")
	got = Select(t.Context(), sub, repo)
	if diff := cmp.Diff([]string{filepath.Join(repo, ".claude", "rules", "digest.md")}, got); diff != "" {
		t.Errorf("Select(t.Context(), sub, repo) mismatch (-want +got):\n%s", diff)
	}
	root := string(filepath.Separator)
	if runtime.GOOS != "windows" {
		got := walk(root, root)
		if diff := cmp.Diff([]string{root}, got); diff != "" {
			t.Errorf("walk(root, root) mismatch (-want +got):\n%s", diff)
		}
	}
}

func TestBundledOnlyWithMarkerAndNoProjectDigest(t *testing.T) {
	base := sandbox(t)
	file := filepath.Join(base, "plugin", "hooks", "elixir-digest.md")
	plain := filepath.Join(base, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Bundled(t.Context(), plain, "", "mix.exs", file); len(got) != 0 {
		t.Errorf("no marker: %v", got)
	}
	write(t, filepath.Join(base, "mixapp", "mix.exs"), "")
	mixapp := filepath.Join(base, "mixapp")
	got := Bundled(t.Context(), mixapp, "", "mix.exs", file)
	if diff := cmp.Diff([]string{file}, got); diff != "" {
		t.Errorf("Bundled(t.Context(), mixapp, marker) mismatch (-want +got):\n%s", diff)
	}
	write(t, filepath.Join(mixapp, ".claude", "rules", "digest.md"), "PROJECT\n")
	if got := Bundled(t.Context(), mixapp, "", "mix.exs", file); len(got) != 0 {
		t.Errorf("project digest: %v", got)
	}
	t.Setenv("BUENZLI_DIGEST", filepath.Join(base, "missing.md"))
	if got := Bundled(t.Context(), filepath.Join(base, "mixapp"), "", "mix.exs", file); len(got) != 0 {
		t.Errorf("override: %v", got)
	}
}

func bundleEnv(t *testing.T, base string, body *string) model.HookEnv {
	t.Helper()
	hooks := filepath.Join(base, "plugin", "hooks")
	if body != nil {
		write(t, filepath.Join(hooks, "elixir-digest.md"), *body)
	}
	return model.HookEnv{PluginRoot: hooks, Options: model.NewOptions(map[string]any{"file": "elixir-digest.md", "marker": "mix.exs"})}
}

func TestBundledNestedMixAppBelowGitRoot(t *testing.T) {
	base := sandbox(t)
	repo := filepath.Join(base, "primary")
	nested := filepath.Join(repo, "apps", "example")
	write(t, filepath.Join(nested, "mix.exs"), "")
	body := "BUNDLED ELIXIR DIGEST\n"
	env := bundleEnv(t, base, &body)
	for _, harness := range []model.Harness{model.Claude, model.Codex} {
		ev := event(filepath.Join(nested, "lib"), repo)
		ev.Harness = harness
		out := text(t, handled(t)(HandleBundled(context.Background(), ev, env)))
		want := preamble + "\n\nProject rule digest (" + pycompat.Path(filepath.Join(env.PluginRoot, "elixir-digest.md")) + "), binding:\nBUNDLED ELIXIR DIGEST"
		if out != want {
			t.Errorf("%s: %q", harness, out)
		}
	}
	if len(logRecords(t)) != 2 || !strings.Contains(logRecords(t)[0], `"outcome":"bundled"`) {
		t.Errorf("log = %v", logRecords(t))
	}
}

func TestHandleBundledBadOptionsAndUnreadableFile(t *testing.T) {
	base := sandbox(t)
	write(t, filepath.Join(base, "mixapp", "mix.exs"), "")
	ev := event(filepath.Join(base, "mixapp"), "")
	for _, opts := range []map[string]any{nil, {"file": "x"}, {"marker": "mix.exs"}, {"file": 3, "marker": "mix.exs"}, {"file": "", "marker": "mix.exs"}} {
		if d := handled(t)(HandleBundled(context.Background(), ev, model.HookEnv{PluginRoot: base, Options: model.NewOptions(opts)})); len(d.Context) != 0 {
			t.Errorf("options %v: %v", opts, d)
		}
	}
	out := text(t, handled(t)(HandleBundled(context.Background(), ev, bundleEnv(t, base, nil))))
	if !strings.HasPrefix(out, preamble) || !strings.Contains(out, notLoaded) || !strings.Contains(out, "BUENZLI_PROJECT_ROOT applies only outside") || strings.Contains(out, "Project rule digest") {
		t.Errorf("out = %q", out)
	}
	if len(logRecords(t)) != 1 || !strings.Contains(logRecords(t)[0], `"outcome":"no_digest"`) {
		t.Errorf("log = %v", logRecords(t))
	}
}

func TestCoreGuidance(t *testing.T) {
	base := sandbox(t)
	write(t, filepath.Join(base, "mixapp", "mix.exs"), "")
	empty := filepath.Join(base, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if d := handled(t)(Handle(ctx, event(filepath.Join(base, "mixapp"), ""), coreEnv("mix.exs"))); len(d.Context) != 0 {
		t.Errorf("mix project: %v", d)
	}
	t.Setenv("BUENZLI_PROJECT_ROOT", filepath.Join(base, "mixapp"))
	// the resolver (not under test here) would start at the configured root: the marker is there
	if d := handled(t)(Handle(ctx, event(filepath.Join(base, "mixapp"), ""), coreEnv("mix.exs"))); len(d.Context) != 0 {
		t.Errorf("marker at the start: %v", d)
	}
	// no marker found: worktree guidance, named for the harness
	for harness, name := range map[model.Harness]string{model.Codex: "Codex", model.Claude: "Claude Code"} {
		t.Run(string(harness), func(t *testing.T) {
			ev := event(empty, "")
			ev.Harness = harness
			out := text(t, handled(t)(Handle(ctx, ev, coreEnv())))
			if out != preamble+"\n\n"+notLoaded+worktreeGuidance(harness) || !strings.Contains(out, "Start "+name+" in the intended worktree") {
				t.Errorf("%s: %q", harness, out)
			}
		})
	}
	// markers that are not strings or are empty never match
	env := model.HookEnv{Options: model.NewOptions(map[string]any{"bundle_markers": []any{3, "", nil}})}
	if out := text(t, handled(t)(Handle(ctx, event(empty, ""), env))); !strings.Contains(out, notLoaded) {
		t.Errorf("odd markers: %q", out)
	}
	env = model.HookEnv{Options: model.NewOptions(map[string]any{"bundle_markers": "mix.exs"})}
	if out := text(t, handled(t)(Handle(ctx, event(empty, ""), env))); !strings.Contains(out, notLoaded) {
		t.Errorf("markers not a list: %q", out)
	}
	t.Setenv("BUENZLI_PROJECT_ROOT", "")
	if d := handled(t)(Handle(ctx, event(empty, ""), coreEnv())); len(d.Context) != 0 {
		t.Errorf("no project root variable: %v", d)
	}
	t.Setenv("BUENZLI_DIGEST", filepath.Join(base, "missing.md"))
	if out := text(t, handled(t)(Handle(ctx, event(empty, ""), coreEnv("mix.exs")))); out != preamble+"\n\n"+notLoaded+overrideGuidance {
		t.Errorf("override: %q", out)
	}
}

func TestUnreadableProjectDigestGivesGuidance(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a mode-000 file that is unreadable")
	}
	base := sandbox(t)
	file := write(t, filepath.Join(base, "plain", ".claude", "rules", "digest.md"), "SECRET\n")
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	ev := event(filepath.Join(base, "plain"), "")
	out := text(t, handled(t)(Handle(context.Background(), ev, coreEnv("mix.exs"))))
	if !strings.HasPrefix(out, preamble) || strings.Count(out, preamble) != 1 || !strings.Contains(out, notLoaded) ||
		!strings.Contains(out, "Start Codex in the intended worktree") || strings.Contains(out, "SECRET") || strings.Contains(out, "Project rule digest (") {
		t.Errorf("out = %q", out)
	}
	write(t, filepath.Join(base, "plain", "mix.exs"), "")
	if d := handled(t)(HandleBundled(context.Background(), ev, bundleEnv(t, base, nil))); len(d.Context) != 0 {
		t.Errorf("bundled hook not silent: %v", d)
	}
	t.Setenv("BUENZLI_DIGEST", file)
	out = text(t, handled(t)(Handle(context.Background(), ev, coreEnv("mix.exs"))))
	if !strings.Contains(out, notLoaded) || !strings.Contains(out, "Check that BUENZLI_DIGEST names a readable file") {
		t.Errorf("override: %q", out)
	}
}

func TestOnePreamblePerDelivery(t *testing.T) {
	base := sandbox(t)
	rules := filepath.Join(base, "proj", ".claude", "rules")
	write(t, filepath.Join(rules, "digest.md"), "CORE\n")
	write(t, filepath.Join(rules, "android-digest.md"), "ANDROID\n")
	out := text(t, handled(t)(Handle(context.Background(), event(filepath.Join(base, "proj"), ""), coreEnv("mix.exs"))))
	if strings.Count(out, preamble) != 1 || !strings.HasPrefix(out, preamble) || strings.Count(out, "Project rule digest (") != 2 {
		t.Errorf("out = %q", out)
	}
	if render(load(context.Background(), []string{filepath.Join(base, "missing.md")})) != "" {
		t.Error("an unreadable digest rendered something")
	}
	// both packages for one event: one preamble, one block
	write(t, filepath.Join(base, "mixapp", "mix.exs"), "")
	body := "BUNDLED ELIXIR DIGEST\n"
	env := bundleEnv(t, base, &body)
	ev := event(filepath.Join(base, "mixapp"), "")
	joined := text(t, model.Merge([]model.Decision{
		handled(t)(Handle(context.Background(), ev, coreEnv("mix.exs"))), handled(t)(HandleBundled(context.Background(), ev, env))}))
	if strings.Count(joined, preamble) != 1 || strings.Count(joined, "Project rule digest (") != 1 || strings.Contains(joined, notLoaded) {
		t.Errorf("joined = %q", joined)
	}
}

// TestDigestTextIsDecodedLeniently: a digest is decoded as UTF-8 with invalid bytes replaced and read with
// universal newlines, and the block drops trailing newlines only.
func TestDigestTextLikePython(t *testing.T) {
	base := sandbox(t)
	file := filepath.Join(base, "proj", ".claude", "rules", "digest.md")
	write(t, file, "a\r\nb\rc\xe2\x82 d\xf0\x9f\x98\x80 \xed\xa0\x80 \xc0\x80 \xff\n\n\n")
	out := text(t, handled(t)(Handle(context.Background(), event(filepath.Join(base, "proj"), ""), coreEnv("mix.exs"))))
	want := preamble + "\n\nProject rule digest (" + file + "), binding:\na\nb\nc� d\U0001F600 ��� �� �"
	if out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
	// a digest of only newlines still counts as delivered (an empty block)
	write(t, file, "\n\n")
	out = text(t, handled(t)(Handle(context.Background(), event(filepath.Join(base, "proj"), ""), coreEnv("mix.exs"))))
	if out != preamble+"\n\nProject rule digest ("+file+"), binding:\n" {
		t.Errorf("empty digest: %q", out)
	}
}

func TestLargeDigestNotTruncated(t *testing.T) {
	base := sandbox(t)
	body := strings.Repeat("line of a long digest, padded to make it large enough\n", 4000) + "END MARKER\n"
	write(t, filepath.Join(base, "big", ".claude", "rules", "digest.md"), body)
	out := text(t, handled(t)(Handle(context.Background(), event(filepath.Join(base, "big"), ""), coreEnv("mix.exs"))))
	if !strings.Contains(out, "END MARKER") || len(out) <= len(body) {
		t.Errorf("digest truncated: %d of %d", len(out), len(body))
	}
}

func TestDeliveryRecord(t *testing.T) {
	base := sandbox(t)
	file := write(t, filepath.Join(base, "proj", ".claude", "rules", "digest.md"), "X\n")
	ev := event(filepath.Join(base, "proj", "lib"), filepath.Join(base, "proj"))
	ev.AgentType = ""
	_ = handled(t)(Handle(context.Background(), ev, coreEnv("mix.exs")))
	rec := logRecords(t)[0]
	for _, want := range []string{`"event":"subagent_start"`, `"harness":"codex"`, `"session_id":"s1"`, `"agent_id":"child"`,
		`"cwd":` + jsonString(filepath.Join(base, "proj", "lib")), `"project_root":` + jsonString(filepath.Join(base, "proj")),
		`"outcome":"delivered"`, `"delivered_digest_paths":[` + jsonString(file) + `]`} {
		if !strings.Contains(rec, want) {
			t.Errorf("record %s lacks %s", rec, want)
		}
	}
	if strings.Contains(rec, "agent_type") {
		t.Errorf("record names an agent_type: %s", rec)
	}
	// no root: the record names the start folder; no delivery: an empty list
	t.Setenv("BUENZLI_DIGEST", filepath.Join(base, "missing.md"))
	_ = handled(t)(Handle(context.Background(), event(filepath.Join(base, "x"), ""), coreEnv()))
	rec = logRecords(t)[1]
	if !strings.Contains(rec, `"project_root":`+jsonString(filepath.Join(base, "x"))) || !strings.Contains(rec, `"delivered_digest_paths":[]`) {
		t.Errorf("record = %s", rec)
	}
}

// TestNoGitOnPathNeedsNoGit: selection and delivery never run git themselves (the event carries
// start and root already); with an empty PATH the hook answers as without a root.
func TestNoGitOnPathNeedsNoGit(t *testing.T) {
	base := sandbox(t)
	t.Setenv("PATH", filepath.Join(base, "empty-bin"))
	if _, err := exec.LookPath("git"); err == nil {
		t.Fatal("git is still on PATH")
	}
	file := write(t, filepath.Join(base, "proj", ".claude", "rules", "digest.md"), "X\n")
	got := Select(t.Context(), filepath.Join(base, "proj"), "")
	if diff := cmp.Diff([]string{file}, got); diff != "" {
		t.Errorf("Select(t.Context(), proj, file) mismatch (-want +got):\n%s", diff)
	}
}

// With a stacks-declaring dispatch.json the handlers get the present stacks (HookEnv.Stacks) and
// the digest hooks follow the stack detector instead of walking for the marker file.
func stackEnv(present []string, bundleStacks ...string) model.HookEnv {
	list := []any{}
	for _, s := range bundleStacks {
		list = append(list, s)
	}
	return model.HookEnv{Stacks: present, Options: model.NewOptions(map[string]any{"bundle_markers": []any{"mix.exs"}, "bundle_stacks": list})}
}

func TestHandleUsesThePresentStacksWhenTheFileDeclaresStacks(t *testing.T) {
	base := sandbox(t)
	empty := filepath.Join(base, "empty")
	os.MkdirAll(empty, 0o755)
	write(t, filepath.Join(base, "mixapp", "mix.exs"), "")
	t.Setenv("BUENZLI_PROJECT_ROOT", base)
	ctx := context.Background()
	// the marker file is there, the detector says the stack is absent: guidance (stacks win)
	if out := text(t, handled(t)(Handle(ctx, event(filepath.Join(base, "mixapp"), ""), stackEnv([]string{}, "elixir")))); !strings.Contains(out, notLoaded) {
		t.Errorf("stack absent: %q", out)
	}
	// no marker file, the stack present: silent
	if d := handled(t)(Handle(ctx, event(empty, ""), stackEnv([]string{"elixir"}, "elixir"))); len(d.Context) != 0 {
		t.Errorf("stack present: %v", d)
	}
	// a present stack that has no bundled digest does not count
	if out := text(t, handled(t)(Handle(ctx, event(empty, ""), stackEnv([]string{"other"}, "elixir")))); !strings.Contains(out, notLoaded) {
		t.Errorf("other stack: %q", out)
	}
	// Stacks nil: the marker walk of the file without stacks
	if d := handled(t)(Handle(ctx, event(filepath.Join(base, "mixapp"), ""), stackEnv(nil, "elixir"))); len(d.Context) != 0 {
		t.Errorf("no stacks declared: %v", d)
	}
}

func TestHandleBundledTrustsTheDispatchWhenStacksAreDeclared(t *testing.T) {
	base := sandbox(t)
	file := write(t, filepath.Join(base, "hooks", "elixir-digest.md"), "# bundled\n")
	start := filepath.Join(base, "work")
	os.MkdirAll(start, 0o755) // no mix.exs anywhere: only the dispatch's stack detection says Elixir
	env := model.HookEnv{PluginRoot: filepath.Dir(file), Stacks: []string{"elixir"},
		Options: model.NewOptions(map[string]any{"file": "elixir-digest.md", "marker": "mix.exs"})}
	if out := text(t, handled(t)(HandleBundled(context.Background(), event(start, ""), env))); !strings.Contains(out, "# bundled") {
		t.Errorf("declared stacks: %q", out)
	}
	env.Stacks = nil
	if d := handled(t)(HandleBundled(context.Background(), event(start, ""), env)); len(d.Context) != 0 {
		t.Errorf("no stacks declared and no marker: %v", d)
	}
	// a project digest still wins
	write(t, filepath.Join(start, ".claude", "rules", "digest.md"), "# own\n")
	env.Stacks = []string{"elixir"}
	if d := handled(t)(HandleBundled(context.Background(), event(start, ""), env)); len(d.Context) != 0 {
		t.Errorf("project digest present: %v", d)
	}
}

// jsonString is s as the record writes it (on Windows the backslashes of a path are escaped).
func jsonString(s string) string { return pycompat.JSONString(s) }

// TestDigestOverTheCapIsSkippedAndLogged: a digest over MaxDigestBytes is not read, and the
// skip is one hook log line.
func TestDigestOverTheCapIsSkippedAndLogged(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	small, big := filepath.Join(dir, "small.md"), filepath.Join(dir, "big.md")
	if err := os.WriteFile(small, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, []byte(strings.Repeat("x", MaxDigestBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	got := load(context.Background(), []string{big, small})
	if len(got) != 1 || got[0].path != small {
		t.Fatalf("load = %v", got)
	}
	data, err := os.ReadFile(logPath)
	if err != nil || strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), `"outcome":"skipped"`) {
		t.Fatalf("log = %q, %v", data, err)
	}
}

// TestUnreadableDigestLogged: a digest, or a rules folder, that cannot be read is one hook log
// line with its kind, never a silent drop.
func TestUnreadableDigestLogged(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file mode that denies the read")
	}
	for _, c := range []struct{ name, locked string }{
		{"digest file", filepath.Join(".claude", "rules", "go-digest.md")},
		{"rules folder", filepath.Join(".claude", "rules")},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := sandbox(t)
			logPath := filepath.Join(base, "hook.log")
			t.Setenv("BUENZLI_CREDO_LOG", logPath)
			write(t, filepath.Join(base, ".claude", "rules", "digest.md"), "A\n")
			write(t, filepath.Join(base, ".claude", "rules", "go-digest.md"), "B\n")
			locked := filepath.Join(base, c.locked)
			info, err := os.Stat(locked)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(locked, info.Mode().Perm()) }) // for TempDir's removal
			handled(t)(Handle(t.Context(), event(base, ""), coreEnv()))
			data, err := os.ReadFile(logPath)
			if err != nil || strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), `"error":"permission"`) || !strings.Contains(string(data), jsonString(locked)) {
				t.Errorf("hook log = %q, %v; want one line with \"error\":\"permission\" naming %s", data, err, locked)
			}
		})
	}
}

// A folder on the walk without .claude/rules is no read error: nothing is logged for it.
func TestWalkWithoutRulesFoldersLogsNothing(t *testing.T) {
	base := sandbox(t)
	logPath := filepath.Join(base, "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	repo := filepath.Join(base, "repo")
	start := filepath.Join(repo, "sub", "dir")
	if err := os.MkdirAll(start, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, ".claude", "rules", "digest.md"), "A\n")
	handled(t)(Handle(t.Context(), event(start, repo), coreEnv()))
	if data, err := os.ReadFile(logPath); !os.IsNotExist(err) {
		t.Errorf("hook log = %q, %v; want none", data, err)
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

// TestWalkThroughALinkReachesTheRoot: a start spelled through a link to the root still walks up to
// the root and collects its rules folder.
func TestWalkThroughALinkReachesTheRoot(t *testing.T) {
	base := sandbox(t)
	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "sub", "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, ".claude", "rules", "digest.md"), "TOPLEVEL\n")
	link := filepath.Join(base, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skipf("no symlink: %v", err)
	}
	start := filepath.Join(link, "sub", "dir")
	if diff := cmp.Diff([]string{start, filepath.Join(link, "sub"), link}, walk(start, repo)); diff != "" {
		t.Errorf("walk(start through the link, repo) mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{filepath.Join(link, ".claude", "rules", "digest.md")}, Select(t.Context(), start, repo)); diff != "" {
		t.Errorf("Select(t.Context(), start through the link, repo) mismatch (-want +got):\n%s", diff)
	}
}

// TestUnreadableWorktreesLogged: a worktree folder that cannot be listed or looked into is one
// hook log line.
func TestUnreadableWorktreesLogged(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder mode that denies the read")
	}
	for _, c := range []struct{ name, locked, logged string }{
		{"worktrees folder", ".worktrees", ".worktrees"},
		{"old worktrees folder", filepath.Join(".claude", "worktrees"), filepath.Join(".claude", "worktrees")},
		{"one worktree", filepath.Join(".worktrees", "a"), filepath.Join(".worktrees", "a", ".claude", "rules")},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := sandbox(t)
			logPath := filepath.Join(base, "hook.log")
			t.Setenv("BUENZLI_CREDO_LOG", logPath)
			locked := filepath.Join(base, c.locked)
			if err := os.MkdirAll(locked, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(locked, 0o755) }) // for TempDir's removal
			Select(t.Context(), base, "")
			data, err := os.ReadFile(logPath)
			logged := filepath.Join(base, c.logged)
			if err != nil || strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), `"error":"permission"`) || !strings.Contains(string(data), jsonString(logged)) {
				t.Errorf("hook log = %q, %v; want one line with \"error\":\"permission\" naming %s", data, err, logged)
			}
		})
	}
}

// A digest that cannot be looked at (a link to itself) is one hook log line.
func TestDigestLinkLoopLogged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs symlinks")
	}
	base := sandbox(t)
	logPath := filepath.Join(base, "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	rules := filepath.Join(base, ".claude", "rules")
	write(t, filepath.Join(rules, "digest.md"), "A\n")
	loop := filepath.Join(rules, "go-digest.md")
	if err := os.Symlink("go-digest.md", loop); err != nil {
		t.Fatal(err)
	}
	Select(t.Context(), base, "")
	data, err := os.ReadFile(logPath)
	if err != nil || strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), jsonString(loop)) {
		t.Errorf("hook log = %q, %v; want one line naming %s", data, err, loop)
	}
}

// What is not there is no read error: no worktree folders, a plain file among them, a worktree
// without rules or with a file in their place, a dangling digest link.
func TestMissingWorktreeRulesLogNothing(t *testing.T) {
	base := sandbox(t)
	logPath := filepath.Join(base, "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	Select(t.Context(), base, "")
	write(t, filepath.Join(base, ".worktrees", "notes.txt"), "x")
	write(t, filepath.Join(base, ".worktrees", "odd", ".claude", "rules"), "x")
	if err := os.MkdirAll(filepath.Join(base, ".worktrees", "bare"), 0o755); err != nil {
		t.Fatal(err)
	}
	rules := filepath.Join(base, ".claude", "rules")
	if err := os.MkdirAll(rules, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(rules, "digest.md")); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	Select(t.Context(), base, "")
	if data, err := os.ReadFile(logPath); !os.IsNotExist(err) {
		t.Errorf("hook log = %q, %v; want none", data, err)
	}
}
