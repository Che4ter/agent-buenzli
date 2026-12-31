package denycommit

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

const (
	pkg     = "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2024\"\n"
	summary = `{"fields":{"bans":{"errors":0}},"type":"summary"}` + "\n"
	seeAll  = ". Run there: " + handCommand
	header  = "cargo deny finds these errors in the workspace (some may be older than this commit):"
)

// diagnostic is one line of cargo-deny about the crate name.
func diagnostic(severity, code, name, message string) string {
	return fmt.Sprintf(`{"fields":{"code":%q,"graphs":[{"Krate":{"name":%q,"version":"1.0.0"}}],"message":%q,"severity":%q},"type":"diagnostic"}`,
		code, name, message, severity) + "\n"
}

// badConfig is what cargo-deny prints for one mistake in its configuration.
func badConfig(code, span string, line int, label, message string) string {
	return fmt.Sprintf(`{"fields":{"code":%q,"labels":[{"column":1,"line":%d,"message":%q,"span":%q}],"message":%q,"severity":"error"},"type":"diagnostic"}`,
		code, line, label, span, message) + "\n"
}

// logged is a log line of cargo-deny.
func logged(message string) string {
	return fmt.Sprintf(`{"fields":{"level":"ERROR","message":%q},"type":"log"}`, message) + "\n"
}

// stub answers every cargo call with out and err and keeps the calls.
type stub struct {
	out   toolrun.Output
	err   error
	calls []toolrun.Call
}

func (s *stub) run(_ context.Context, c toolrun.Call) (toolrun.Output, error) {
	s.calls = append(s.calls, c)
	return s.out, s.err
}

func (s *stub) folders() []string {
	var out []string
	for _, c := range s.calls {
		out = append(out, c.Dir)
	}
	return out
}

func says(code int, stderr string) *stub {
	return &stub{out: toolrun.Output{Code: code, Stderr: []byte(stderr)}}
}

func write(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repo is a Git repository with the files committed.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		write(t, root, name, text)
	}
	rusttest.Git(t, root, "init", "-q")
	rusttest.Git(t, root, "add", ".")
	rusttest.Git(t, root, "commit", "-qm", "c")
	return root
}

// changed is a package with a cargo-deny configuration and a changed Cargo.toml.
func changed(t *testing.T) string {
	t.Helper()
	root := repo(t, map[string]string{"Cargo.toml": pkg, "deny.toml": "", "src/lib.rs": ""})
	write(t, root, "Cargo.toml", pkg+"[dependencies]\n")
	return root
}

func handle(ctx context.Context, t *testing.T, s *stub, root string, env model.HookEnv) []string {
	t.Helper()
	ev := model.Event{Kind: model.PreShell, Cwd: root, Root: root, SessionID: "s", Command: "git commit -m x"}
	d, err := check(cargoproj.Seams{Run: s.run}).Commit()(ctx, ev, env)
	if err != nil || len(d.Block) != 0 {
		t.Fatalf("handle = %+v, %v; want no error and no block", d, err)
	}
	return d.Context
}

func want(t *testing.T, got []string, lines ...string) {
	t.Helper()
	var text []string
	if len(lines) > 0 {
		text = []string{strings.Join(lines, "\n")}
	}
	if diff := cmp.Diff(text, got); diff != "" {
		t.Errorf("context (-want +got):\n%s", diff)
	}
}

// skipLine is the line that tells once why nothing was checked in the project root.
func skipLine(why, fix string) string {
	return "Rust check skipped in the project root: " + why + ". " + fix + ", then the checks resume."
}

func TestErrorsAreToldOnce(t *testing.T) {
	root, env := changed(t), model.HookEnv{DataDir: t.TempDir()}
	s := says(2, diagnostic("error", "banned", "evil", "crate 'evil = 1.0.0' is explicitly banned")+
		diagnostic("warning", "duplicate", "syn", "found 2 duplicate entries for crate 'syn'")+summary)
	banned := "- banned: crate 'evil = 1.0.0' is explicitly banned"
	want(t, handle(t.Context(), t, s, root, env), header, banned)
	if diff := cmp.Diff([]toolrun.Call{{Dir: root, Name: "cargo", Args: args, MaxErr: maxOutput}}, s.calls); diff != "" {
		t.Errorf("calls (-want +got):\n%s", diff)
	}
	want(t, handle(t.Context(), t, s, root, env), "cargo deny: 1 error told before is still open in the workspace.")

	s.out.Stderr = []byte(diagnostic("error", "unlicensed", "odd", "odd = 1.0.0 is unlicensed") + string(s.out.Stderr))
	want(t, handle(t.Context(), t, s, root, env), header, "- unlicensed: odd = 1.0.0 is unlicensed",
		"cargo deny: 1 error told before is still open in the workspace.")
}

func TestNothingToTell(t *testing.T) {
	s := says(0, diagnostic("warning", "duplicate", "syn", "found 2 duplicate entries for crate 'syn'")+summary)
	want(t, handle(t.Context(), t, s, changed(t), model.HookEnv{DataDir: t.TempDir()}))
	if len(s.calls) != 1 {
		t.Errorf("cargo ran %d times, want once", len(s.calls))
	}
}

// TestWhichWorkspaces: a workspace is checked when it has a configuration and the commit may change
// what cargo-deny says of it.
func TestWhichWorkspaces(t *testing.T) {
	workspace := map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"a\"]\n", "a/Cargo.toml": pkg, "a/src/lib.rs": "", "deny.toml": "", "fuzz/Cargo.toml": pkg + "[workspace]\n", "fuzz/Cargo.lock": ""}
	below := map[string]string{"deny.toml": "", "rust/Cargo.toml": pkg, "rust/fuzz/Cargo.toml": pkg + "[workspace]\n", "tool/Cargo.toml": pkg, "tool/deny.toml": ""}
	beside := map[string]string{"Cargo.toml": pkg + "[workspace]\nexclude = [\"sub\"]\n", "sub/deny.toml": "", "sub/x/Cargo.toml": pkg, "sub/y/Cargo.toml": pkg, "sub/y/deny.toml": ""}
	member := map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"a\"]\n", "a/Cargo.toml": pkg, "a/deny.toml": "", "deny.toml": "", ".config/deny.toml": ""}
	many := map[string]string{"deny.toml": ""}
	var manyFolders []string
	for i := range 25 {
		folder := fmt.Sprintf("p%02d", i)
		many[folder+"/Cargo.toml"] = pkg
		manyFolders = append(manyFolders, folder)
	}
	for name, tc := range map[string]struct {
		files  map[string]string
		change []string
		delete string
		want   []string
	}{
		"a source file":                                {files: workspace, change: []string{"a/src/lib.rs"}},
		"nothing":                                      {files: workspace},
		"no configuration":                             {files: map[string]string{"Cargo.toml": pkg}, change: []string{"Cargo.toml"}},
		"a member's manifest":                          {files: workspace, change: []string{"a/Cargo.toml"}, want: []string{"."}},
		"a new lock file":                              {files: workspace, change: []string{"Cargo.lock"}, want: []string{"."}},
		"the configuration":                            {files: workspace, change: []string{"deny.toml"}, want: []string{"."}},
		"several files, one run":                       {files: workspace, change: []string{"deny.toml", "Cargo.toml", "a/Cargo.toml"}, want: []string{"."}},
		"a deleted manifest":                           {files: workspace, delete: "a/Cargo.toml", want: []string{"."}},
		"a deleted configuration":                      {files: workspace, delete: "deny.toml"},
		"a workspace inside, without its own":          {files: workspace, change: []string{"fuzz/Cargo.lock"}},
		"hidden configuration":                         {files: map[string]string{"Cargo.toml": pkg, ".deny.toml": ""}, change: []string{"Cargo.toml"}, want: []string{"."}},
		"configuration in .cargo":                      {files: map[string]string{"Cargo.toml": pkg, ".cargo/deny.toml": ""}, change: []string{".cargo/deny.toml"}, want: []string{"."}},
		"configuration in .config":                     {files: map[string]string{"Cargo.toml": pkg, ".config/deny.toml": ""}, change: []string{"Cargo.toml"}, want: []string{"."}},
		"license exceptions":                           {files: workspace, change: []string{"deny.exceptions.toml"}, want: []string{"."}},
		"a configuration above":                        {files: below, change: []string{"rust/Cargo.toml"}, want: []string{"rust"}},
		"the configuration above changes":              {files: below, change: []string{"deny.toml"}, want: []string{"rust"}},
		"more workspaces below it than one could name": {files: many, change: []string{"deny.toml"}, want: manyFolders},
		"a configuration below a manifest":             {files: beside, change: []string{"sub/deny.toml"}, want: []string{"sub/x"}},
		"a configuration in a member's folder":         {files: member, change: []string{"a/deny.toml"}},
		"a deleted configuration with one above":       {files: member, delete: "deny.toml", want: []string{"."}},
		"a copy in the build folder":                   {files: map[string]string{"Cargo.toml": pkg, "deny.toml": ""}, change: []string{"target/package/x/Cargo.toml"}},
		"a vendored crate":                             {files: map[string]string{"Cargo.toml": pkg, "deny.toml": "", "vendor/x/Cargo.toml": pkg, "vendor/x/.cargo-checksum.json": "{}"}, change: []string{"vendor/x/Cargo.toml"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := repo(t, tc.files)
			for _, f := range tc.change {
				write(t, root, f, tc.files[f]+"# changed\n")
			}
			if tc.delete != "" {
				if err := os.Remove(filepath.Join(root, tc.delete)); err != nil {
					t.Fatal(err)
				}
			}
			var folders []string
			for _, f := range tc.want {
				folders = append(folders, filepath.Join(root, f))
			}
			s := says(0, summary)
			want(t, handle(t.Context(), t, s, root, model.HookEnv{}))
			got := s.folders()
			slices.Sort(got)
			if diff := cmp.Diff(folders, got); diff != "" {
				t.Errorf("cargo deny ran in (-want +got):\n%s", diff)
			}
		})
	}
}

func TestFolderOfAWorkspaceBelowIsNamed(t *testing.T) {
	root := repo(t, map[string]string{"rust/Cargo.toml": pkg, "rust/deny.toml": ""})
	write(t, root, "rust/Cargo.toml", pkg+"# changed\n")
	s := says(2, diagnostic("error", "unlicensed", "odd", "odd = 1.0.0 is unlicensed")+summary)
	want(t, handle(t.Context(), t, s, root, model.HookEnv{}), header, "- unlicensed: odd = 1.0.0 is unlicensed [rust]")
}

// The texts are what cargo-deny 0.22.3, cargo 1.101.0 and rustup 1.29.4 printed, with the folders
// written as /w.
func TestNotCheckedIsToldOnce(t *testing.T) {
	const offline = "error: no matching package named `serde` found\nlocation searched: crates.io index\nrequired by package `app v0.1.0 (/w/app)`\nnote: offline mode (via `--offline`) can sometimes cause surprising resolution failures\nhelp: if this error is too confusing you may wish to retry without `--offline`\n"
	locked := func(verb string) string {
		return "error: cannot " + verb + " the lock file /w/Cargo.lock because --locked was passed to prevent this\nhelp: to generate the lock file without accessing the network, remove the --locked flag and use --offline instead.\n"
	}
	both := func(text string) string {
		return logged("failed to fetch crates: "+text) + logged("`cargo metadata` exited with an error: "+text)
	}
	const see = "Run the command there to see the whole error"
	for name, tc := range map[string]struct {
		out  toolrun.Output
		err  error
		want string
	}{
		"no cargo":      {err: &exec.Error{Name: "cargo", Err: exec.ErrNotFound}, want: skipLine("cargo is not on PATH", "Put cargo on PATH")},
		"no cargo-deny": {out: toolrun.Output{Code: 101, Stderr: []byte("error: no such command: `deny`\n\nhelp: a command with a similar name exists: `bench`\n")}, want: skipLine("cargo-deny is not installed", "Run cargo install --locked cargo-deny, or put its release binary on PATH")},
		"no toolchain": {out: toolrun.Output{Code: 1, Stderr: []byte("error: toolchain '1.70.0-x86_64-unknown-linux-gnu' is not installed\nhelp: run `rustup toolchain install` to install it\n")},
			want: skipLine("the toolchain rust-toolchain.toml names is not installed (the hooks never download)", "Run rustup toolchain install")},
		"not downloaded": {out: toolrun.Output{Code: 1, Stderr: []byte(both(offline))},
			want: skipLine("a dependency is not downloaded (the hooks never download)", "Run cargo fetch and commit Cargo.lock if it changed")},
		"no lock file":  {out: toolrun.Output{Code: 1, Stderr: []byte(both(locked("create")))}, want: skipLine("Cargo.lock is missing", "Run cargo generate-lockfile")},
		"old lock file": {out: toolrun.Output{Code: 1, Stderr: []byte(both(locked("update")))}, want: skipLine("Cargo.lock does not match the manifests", "Run cargo check and commit Cargo.lock")},
		"broken configuration": {out: toolrun.Output{Code: 1, Stderr: []byte(logged("failed to parse config from '/w/deny.toml': unexpected eof encountered"))},
			want: skipLine("cargo deny: error: failed to parse config from '/w/deny.toml': unexpected eof encountered", see)},
		"unknown key": {out: toolrun.Output{Code: 1, Stderr: []byte(`{"fields":{"code":"unexpected-keys","labels":[{"column":1,"line":8,"message":"","span":"foo"}],"message":"found 1 unexpected keys","severity":"error"},"type":"diagnostic"}` + "\n" + logged("failed to deserialize config from '/w/deny.toml'"))},
			want: skipLine("cargo deny: deny.toml:8: \"foo\": found 1 unexpected keys", see)},
		"several mistakes": {out: toolrun.Output{Code: 1, Stderr: []byte(badConfig("custom", "MIIT", 2, "", "unknown term") + badConfig("wanted", "MIT", 5, "expected an array", "") + badConfig("custom", "A", 6, "", "unknown term") + badConfig("custom", "B", 7, "", "unknown term") + logged("failed to validate configuration file /w/deny.toml"))},
			want: skipLine("cargo deny: deny.toml:2: \"MIIT\": unknown term; deny.toml:5: \"MIT\": expected an array; deny.toml:6: \"A\": unknown term; 1 more", see)},
		"errors unread": {out: toolrun.Output{Code: 2, Stderr: []byte(summary)}, want: skipLine("cargo deny: it ended with code 2 and no error that this hook can read", see)},
		"broken member": {out: toolrun.Output{Code: 1, Stderr: []byte(logged("`cargo metadata` exited with an error: error: extra characters"))}, want: skipLine("cargo deny: error: extra characters", see)},
		"killed":        {out: toolrun.Output{Code: -1}, want: skipLine("cargo deny: it ended without a summary", see)},
		"output cut":    {out: toolrun.Output{Code: 2, StderrTruncated: true, Stderr: []byte(diagnostic("error", "banned", "evil", "crate 'evil = 1.0.0' is explicitly banned"))}, want: "Not checked by cargo deny (its output is too long for this hook): the project root" + seeAll},
	} {
		t.Run(name, func(t *testing.T) {
			root, env := changed(t), model.HookEnv{DataDir: t.TempDir()}
			s := &stub{out: tc.out, err: tc.err}
			want(t, handle(t.Context(), t, s, root, env), tc.want)
			want(t, handle(t.Context(), t, s, root, env))
		})
	}
}

func TestEndOfTheBudgetIsToldEachTime(t *testing.T) {
	root, env := changed(t), model.HookEnv{DataDir: t.TempDir()}
	s := &stub{out: toolrun.Output{Code: -1, Stderr: []byte(diagnostic("error", "banned", "evil", "crate 'evil = 1.0.0' is explicitly banned"))}, err: context.DeadlineExceeded}
	for range 2 {
		want(t, handle(t.Context(), t, s, root, env), "Not checked by cargo deny (time): the project root"+seeAll)
	}
}

func TestFailedGitIsTold(t *testing.T) {
	for name, file := range map[string]string{"no list of the changes": ".git/index", "no root": ".git/HEAD"} {
		t.Run(name, func(t *testing.T) {
			root, env := changed(t), model.HookEnv{DataDir: t.TempDir()}
			write(t, root, file, "damaged")
			s := says(0, summary)
			want(t, handle(t.Context(), t, s, root, env), "Not checked by cargo deny (git failed): the changed Cargo manifests in the project root")
			want(t, handle(t.Context(), t, s, root, env))
		})
	}
}

func TestSwitchedOff(t *testing.T) {
	s := says(0, summary)
	want(t, handle(t.Context(), t, s, changed(t), model.HookEnv{SwitchedOff: func(string, string) bool { return true }}))
	if len(s.calls) != 0 {
		t.Errorf("cargo ran %d times in a project that switches the hook off", len(s.calls))
	}
}

// TestSwitchedOffBelow: the configuration changes in a project that has the hooks on, a workspace it
// applies to lies in one that switches them off.
func TestSwitchedOffBelow(t *testing.T) {
	root := repo(t, map[string]string{"deny.toml": "", "x/Cargo.toml": pkg, "y/Cargo.toml": pkg})
	write(t, root, "deny.toml", "# changed\n")
	s := says(0, summary)
	off := func(dir, _ string) bool { return filepath.Base(dir) == "y" }
	want(t, handle(t.Context(), t, s, root, model.HookEnv{SwitchedOff: off}))
	if diff := cmp.Diff([]string{filepath.Join(root, "x")}, s.folders()); diff != "" {
		t.Errorf("cargo deny ran in (-want +got):\n%s", diff)
	}
}

// TestSameTextNewError: an error is told although one that reads alike was told before.
func TestSameTextNewError(t *testing.T) {
	file := func(path string) string {
		return fmt.Sprintf(`{"fields":{"code":"detected-executable","graphs":[{"Krate":{"name":"w","version":"1.0.0"}}],"message":"detected executable","notes":["path = '%s'"],"severity":"error"},"type":"diagnostic"}`, path) + "\n"
	}
	root, env := changed(t), model.HookEnv{DataDir: t.TempDir()}
	line := "- detected-executable: w 1.0.0: detected executable (path = '%s')"
	want(t, handle(t.Context(), t, says(2, file("a")+summary), root, env), header, fmt.Sprintf(line, "a"))
	want(t, handle(t.Context(), t, says(2, file("a")+file("b")+summary), root, env), header, fmt.Sprintf(line, "b"),
		"cargo deny: 1 error told before is still open in the workspace.")
}

// TestNextMistake: correcting one mistake of the configuration does not hide the next.
func TestNextMistake(t *testing.T) {
	root, env := changed(t), model.HookEnv{DataDir: t.TempDir()}
	for _, term := range []string{"MIIT", "APACHE2"} {
		s := says(1, badConfig("custom", term, 2, "", "unknown term")+logged("failed to deserialize config from '/w/deny.toml'"))
		want(t, handle(t.Context(), t, s, root, env), skipLine("cargo deny: deny.toml:2: \""+term+"\": unknown term", "Run the command there to see the whole error"))
	}
}

// TestErrorsBeforeACrash: what cargo-deny found before it ended early is told as found.
func TestErrorsBeforeACrash(t *testing.T) {
	s := says(-1, diagnostic("error", "banned", "evil", "crate 'evil = 1.0.0' is explicitly banned"))
	want(t, handle(t.Context(), t, s, changed(t), model.HookEnv{DataDir: t.TempDir()}), header, "- banned: crate 'evil = 1.0.0' is explicitly banned",
		skipLine("cargo deny: it ended without a summary", "Run the command there to see the whole error"))
}

// TestManyLateWorkspaces: the workspaces without time are one line, so the errors keep their room.
func TestManyLateWorkspaces(t *testing.T) {
	files := map[string]string{"deny.toml": ""}
	for i := range 40 {
		files[fmt.Sprintf("p%02d/Cargo.toml", i)] = pkg
	}
	root := repo(t, files)
	write(t, root, "deny.toml", "# changed\n")
	calls := 0
	h := check(cargoproj.Seams{Run: func(context.Context, toolrun.Call) (toolrun.Output, error) {
		if calls++; calls > 1 {
			return toolrun.Output{Code: -1}, context.DeadlineExceeded
		}
		return toolrun.Output{Code: 2, Stderr: []byte(diagnostic("error", "banned", "evil", "crate 'evil = 1.0.0' is explicitly banned") + summary)}, nil
	}})
	ev := model.Event{Kind: model.PreShell, Cwd: root, Root: root, SessionID: "s", Command: "git commit -m x"}
	env := model.HookEnv{DataDir: t.TempDir(), Budget: model.Budget{Unit: model.Bytes, Max: 10_000}, Room: 1000}
	d, err := h.Commit()(t.Context(), ev, env)
	if err != nil {
		t.Fatal(err)
	}
	want(t, d.Context, header, "- banned: crate 'evil = 1.0.0' is explicitly banned [p00]",
		"Not checked by cargo deny (time): p01, p02, p03, p04, p05 and 34 more folders. Run there: "+handCommand)
}

func TestErrorsWithoutRoomAreCounted(t *testing.T) {
	s := says(2, diagnostic("error", "unlicensed", "a", strings.Repeat("x", 250))+summary)
	env := model.HookEnv{DataDir: t.TempDir(), Budget: model.Budget{Unit: model.Bytes, Max: 10_000}, Room: 200}
	root := changed(t)
	for range 2 {
		want(t, handle(t.Context(), t, s, root, env), "cargo deny: 1 finding has no room in this message.")
	}
}

func TestLongList(t *testing.T) {
	var out strings.Builder
	for i := range 15 {
		out.WriteString(diagnostic("error", "unlicensed", fmt.Sprintf("c%d", 10+i), fmt.Sprintf("c%d = 1.0.0 is unlicensed", 10+i)))
	}
	s := says(2, out.String()+summary)
	root, env := changed(t), model.HookEnv{DataDir: t.TempDir()}
	got := handle(t.Context(), t, s, root, env)
	if len(got) != 1 || !strings.HasSuffix(got[0], "- unlicensed: c21 = 1.0.0 is unlicensed\n… and 3 more") {
		t.Errorf("first commit: %q, want the first 12 and how many more", got)
	}
	want(t, handle(t.Context(), t, s, root, env), header, "- unlicensed: c22 = 1.0.0 is unlicensed", "- unlicensed: c23 = 1.0.0 is unlicensed",
		"- unlicensed: c24 = 1.0.0 is unlicensed", "cargo deny: 12 errors told before are still open in the workspace.")
	for _, room := range []int{0, 60, 200, 400} {
		b := model.Budget{Unit: model.Bytes, Max: 10_000}
		got := handle(t.Context(), t, s, root, model.HookEnv{DataDir: t.TempDir(), Budget: b, Room: room})
		if text := strings.Join(got, ""); len(text) > room {
			t.Errorf("room %d: %d bytes", room, len(text))
		}
	}
}

func TestExplain(t *testing.T) {
	rep := explain.New()
	s := says(0, summary)
	root := changed(t)
	handle(t.Context(), t, s, root, model.HookEnv{Explain: rep})
	for _, line := range []string{"file: Cargo.toml, differs from HEAD", "workspace: " + root + "\n", "rules: deny.toml", "would run: cargo deny --offline --locked"} {
		if !strings.Contains(rep.String(), line) {
			t.Errorf("explain = %s\nwant %q in it", rep.String(), line)
		}
	}
	if len(s.calls) != 0 {
		t.Errorf("explain ran cargo %d times", len(s.calls))
	}
}

func TestLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	t.Setenv(cargoproj.LogVariable, path)
	root := changed(t)
	handle(t.Context(), t, says(2, diagnostic("error", "unlicensed", "odd", "odd = 1.0.0 is unlicensed")+summary), root, model.HookEnv{})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	if rec["outcome"] != "checked" || rec["workspace"] != root || rec["errors"] != 1.0 {
		t.Errorf("log = %s", data)
	}
}
