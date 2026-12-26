package speccheck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/stacks"
)

type fakeResolver struct{}

func (fakeResolver) Names(span string) []Name {
	if strings.HasPrefix(span, "Mod.") {
		return []Name{{Text: span, Kind: "module"}}
	}
	return nil
}

func (fakeResolver) Resolve(_ context.Context, _ string, n Name) (bool, error) {
	return n.Text == "Mod.Real", nil
}

func put(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup is the tables of a test: the stack detectors fake.always (every start) and fake.never, and
// the fake stack's resolver with fake.always.
func setup(t *testing.T) *Options {
	t.Helper()
	return &Options{
		Stacks: map[string]stacks.Detector{
			"fake.always": func(_ context.Context, start, _ string) (string, error) { return start, nil },
			"fake.never":  func(_ context.Context, _, _ string) (string, error) { return "", nil },
		},
		Resolvers: []StackResolver{{Stack: "fake", Detect: "fake.always", Resolver: fakeResolver{}}},
	}
}

// useResolver makes r the one resolver of o, for stack with detector detect.
func useResolver(o *Options, stack, detect string, r Resolver) {
	o.Resolvers = []StackResolver{{Stack: stack, Detect: detect, Resolver: r}}
}

func run(t *testing.T, o *Options, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := o.Main(t.Context(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestExitCodes(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	put(t, root, "docs/specs/ok.md", "Screens, actors and data flow: not applicable: a refactor\n")
	put(t, root, "docs/specs/bad.md", "# no section\n")
	if code, out, errs := run(t, o, "--root", root, "docs/specs/ok.md"); code != 0 || out != "" || errs != "" {
		t.Fatalf("clean: %d %q %q", code, out, errs)
	}
	if code, _, _ := run(t, o, "--root", root, "docs/specs/ok.md", "docs/specs/bad.md"); code != 1 {
		t.Fatalf("finding: %d", code)
	}
	for _, args := range [][]string{{}, {"--root"}, {"--bogus", "x.md"}, {"--root", root}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			if code, _, errs := run(t, o, args...); code != 2 || !strings.Contains(errs, "usage") {
				t.Fatalf("%v: %d %q", args, code, errs)
			}
		})
	}
	if code, _, _ := run(t, o, "--root", filepath.Join(root, "nope"), "x.md"); code != 2 {
		t.Fatalf("missing root must be a usage error: %d", code)
	}
}

func TestCLINoUIFromConfig(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	put(t, root, "docs/specs/s.md", "# no section\n")
	if code, out, _ := run(t, o, "--root", root, "docs/specs/s.md"); code != 1 || !strings.Contains(out, "SPEC-01") {
		t.Errorf("spec-check --root %s docs/specs/s.md (ui absent) = %d, %q; want 1 and a SPEC-01 finding", root, code, out)
	}
	put(t, root, "buenzli.toml", "[spec]\nui = false\n")
	if code, out, _ := run(t, o, "--root", root, "docs/specs/s.md"); code != 1 || !strings.Contains(out, "SPEC-10") || strings.Contains(out, "SPEC-01") {
		t.Errorf("spec-check (ui = false) = %d, %q; want 1 and a SPEC-10 finding only", code, out)
	}
	put(t, root, "docs/specs/ok.md", structureNA)
	if code, out, errs := run(t, o, "--root", root, "docs/specs/ok.md"); code != 0 || out != "" || errs != "" {
		t.Errorf("spec-check (ui = false, SPEC-10 line) = %d, %q, %q; want 0, no output", code, out, errs)
	}
	put(t, root, "buenzli.toml", "[spec]\nui = true\n")
	if code, _, _ := run(t, o, "--root", root, "docs/specs/s.md"); code != 1 {
		t.Errorf("spec-check (ui = true) = %d, want 1", code)
	}
	put(t, root, "buenzli.toml", "[spec]\nui = \"no\"\n")
	if code, _, errs := run(t, o, "--root", root, "docs/specs/s.md"); code != 2 || !strings.Contains(errs, "ui must be true or false") {
		t.Errorf("spec-check (ui = \"no\") = %d, %q; want 2 and \"ui must be true or false\"", code, errs)
	}
}

// TestCLINoUIKeepsSPEC02: with `ui = false` a flow table that is there is still checked against
// the code.
func TestCLINoUIKeepsSPEC02(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	put(t, root, "buenzli.toml", "[spec]\nui = false\n")
	put(t, root, "docs/specs/s.md", "## Screens, actors and data flow\n\n"+header+sep+
		"| Reserve | `Mod.Real` | r | a | `Mod.Gone` | y | z | none |\n"+structureNA)
	code, out, _ := run(t, o, "--root", root, "docs/specs/s.md")
	want := "docs/specs/s.md:5: SPEC-02: `Mod.Gone` (flow \"Reserve\") is not found in the code; mark a new name `(new)`\n"
	if code != 1 || out != want {
		t.Errorf("spec-check (ui = false, missing name) = %d, %q; want 1, %q", code, out, want)
	}
}

func TestOutputFormat(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	put(t, root, "docs/specs/s.md", "## Screens, actors and data flow\n\n"+header+sep+
		"| Reserve | `Mod.Real` | r | a | `Mod.Gone`, `Mod.Soon` (new) | y | z | none |\n")
	code, out, _ := run(t, o, "--root", root, "docs/specs/s.md")
	want := "docs/specs/s.md:5: SPEC-02: `Mod.Gone` (flow \"Reserve\") is not found in the code; mark a new name `(new)`\n"
	if code != 1 || out != want {
		t.Fatalf("code %d, out %q, want %q", code, out, want)
	}
	// an explicit spec that does not exist is a usage error
	code, out, errs := run(t, o, "--root", root, "docs/specs/none.md")
	if code != 2 || out != "" || !strings.Contains(errs, "no such spec: docs/specs/none.md") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	// the library call (the hook path) reports a note instead
	_, notes, _ := o.CheckSpec(context.Background(), root, "docs/specs/none.md", DefaultGlobs(), []Stack{{Name: "fake"}})
	if len(notes) != 1 || notes[0].Text != "not checked: cannot read the file" {
		t.Fatalf("%v", notes)
	}
	// no resolver for the stacks present
	useResolver(o, "fake", "fake.never", fakeResolver{})
	code, out, _ = run(t, o, "--root", root, "docs/specs/s.md")
	if code != 0 || out != "docs/specs/s.md: note: SPEC-02 not checked: no resolver for the stacks present\n" {
		t.Fatalf("%d %q", code, out)
	}
}

func TestRootDefaultGitRoot(t *testing.T) {
	o := setup(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hermeticGit(t)
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	put(t, root, "docs/specs/bad.md", "# no section\n")
	t.Chdir(filepath.Join(root, "docs"))
	code, out, _ := run(t, o, "specs/bad.md")
	if code != 1 || !strings.HasPrefix(out, "docs/specs/bad.md:1: SPEC-01: ") {
		t.Fatalf("%d %q", code, out)
	}
	// without Git the working folder is the root
	plain := t.TempDir()
	put(t, plain, "bad.md", "# no section\n")
	t.Chdir(plain)
	code, out, _ = run(t, o, "bad.md")
	if code != 1 || !strings.HasPrefix(out, "bad.md:1: SPEC-01: ") {
		t.Fatalf("%d %q", code, out)
	}
}

func TestHooklogSkippedLine(t *testing.T) {
	o := &Options{}
	log := filepath.Join(t.TempDir(), "log.jsonl")
	t.Setenv("BUENZLI_CREDO_LOG", log)
	root := t.TempDir()
	put(t, root, "docs/x.md", "x")
	_, notes, err := o.CheckSpec(context.Background(), root, "docs", DefaultGlobs(), []Stack{{Name: "fake"}}) // a folder: unreadable as a file
	if err != nil || len(notes) != 1 {
		t.Fatalf("%v %v", notes, err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(data), &rec); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	if rec["event"] != "spec_phase" || rec["outcome"] != "skipped" || rec["file"] != "docs" || rec["error"] != "not_regular" {
		t.Fatalf("%v", rec)
	}
}

func TestCheckSpecTooLarge(t *testing.T) {
	o := &Options{}
	root := t.TempDir()
	put(t, root, "big.md", strings.Repeat("a", MaxFileBytes+1))
	fs, _, err := o.CheckSpec(context.Background(), root, "big.md", DefaultGlobs(), nil)
	if err != nil || len(fs) != 1 || fs[0].Text != "too large to check" {
		t.Fatalf("%v %v", fs, err)
	}
}

func TestRepeatedPlanRefusedInEveryForm(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	for _, args := range [][]string{
		{"--root", root, "--plan", "x.md", "--plan", "y.md"},
		{"--root", root, "--plan=x.md", "--plan=y.md"},
		{"--root", root, "--plan", "x.md", "--plan=y.md"},
		{"--root", root, "--plan=x.md", "--plan", "y.md"},
	} {
		t.Run(fmt.Sprint(args[2:]), func(t *testing.T) {
			if code, _, errs := run(t, o, args...); code != 2 || !strings.Contains(errs, "--plan takes one plan") {
				t.Fatalf("%v: %d %q", args, code, errs)
			}
		})
	}
}

// TestHelpNamesStructure: the help text says which rule and section a project without a UI gets.
func TestHelpNamesStructure(t *testing.T) {
	code, out, errs := run(t, setup(t), "--help")
	if code != 0 {
		t.Fatalf("spec-check --help = %d, %q; want 0", code, errs)
	}
	text := strings.Join(strings.Fields(out), " ") // the help is wrapped
	for _, want := range []string{"SPEC-10 applies", `"## Structure and boundaries"`} {
		if !strings.Contains(text, want) {
			t.Errorf("spec-check --help = %q, want %q", text, want)
		}
	}
}

func TestModesUsageErrors(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	for _, args := range [][]string{
		{"--root", root, "--plan"},
		{"--root", root, "--plan", "p.md", "extra.md"},
		{"--root", root, "--staged", "x.md"},
		{"--root", root, "--staged", "--plan", "p.md"},
	} {
		t.Run(fmt.Sprint(args[2:]), func(t *testing.T) {
			if code, _, errs := run(t, o, args...); code != 2 || !strings.Contains(errs, "usage: buenzli spec-check") {
				t.Fatalf("%v: %d %q", args, code, errs)
			}
		})
	}
	if code, _, errs := run(t, o, "--root", root, "--plan", "missing.md"); code != 2 || !strings.Contains(errs, "no such plan: missing.md") {
		t.Fatalf("%d %q", code, errs)
	}
}

func TestPlanCLI(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	put(t, root, "docs/plans/p.md", planDoc("### Task 1: A\n\nFlow: Librarian lists loans (trace: T; query-count: C)\n"))
	code, out, _ := run(t, o, "--root", root, "--plan", "docs/plans/p.md")
	if code != 1 || !strings.HasPrefix(out, "docs/plans/p.md:") || !strings.Contains(out, ": SPEC-08: ") {
		t.Fatalf("%d %q", code, out)
	}
	put(t, root, "docs/plans/p.md", planDoc(goodTasks))
	if code, out, _ := run(t, o, "--root", root, "--plan", "docs/plans/p.md"); code != 0 || out != "" {
		t.Fatalf("%d %q", code, out)
	}
	put(t, root, "docs/plans/q.md", "# no spec line\n")
	if code, out, _ := run(t, o, "--root", root, "--plan", "docs/plans/q.md"); code != 3 || !strings.HasPrefix(out, "docs/plans/q.md: note: ") {
		t.Fatalf("%d %q", code, out)
	}
}

// Exit 3: no finding, and a file that no rule could check. A note about one rule or one name of a
// checked file, a history spec and a plan with nothing to own stay 0.
func TestExitCodeOfAnUncheckedFile(t *testing.T) {
	const notApplicable = "Screens, actors and data flow: not applicable: a refactor\n"
	files := map[string]string{
		"docs/specs/ok.md":        notApplicable,
		"docs/specs/bad.md":       "# no section\n",
		"docs/specs/old.md":       "> **Status (2026-01-01):** history — shipped\n",
		"docs/plans/no-line.md":   "# a plan\n",
		"docs/plans/gone.md":      "**Spec:** docs/specs/gone.md\n",
		"docs/plans/outside.md":   "**Spec:** ../../../x.md\n",
		"docs/plans/no-reason.md": "**Spec:** none\n",
		"docs/plans/none.md":      "**Spec:** none: a fix\n",
		"docs/plans/no-flow.md":   "**Spec:** docs/specs/ok.md\n",
		"docs/plans/bad-spec.md":  "**Spec:** docs/specs/bad.md\n",
		"docs/plans/old-spec.md":  "**Spec:** docs/specs/old.md\n",
		"docs/plans/README.md":    "# The plans\n",
		"docs/plans/shipped.md":   "> **Status (2026-01-01):** history — shipped\n\n# a plan\n",
	}
	o := setup(t)
	root := repo(t)
	for rel, text := range files {
		put(t, root, rel, text)
	}
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"docs/specs/ok.md", "docs/specs/old.md"}, 0},
		{[]string{"--plan", "docs/plans/none.md"}, 0},
		{[]string{"--plan", "docs/plans/no-flow.md"}, 0},
		{[]string{"--plan", "docs/plans/README.md"}, 0},
		{[]string{"--plan", "docs/plans/shipped.md"}, 0},
		{[]string{"--plan", "docs/plans/old-spec.md"}, 0},
		{[]string{"--plan", "docs/plans/bad-spec.md"}, 3},
		{[]string{"--plan", "docs/plans/no-line.md"}, 3},
		{[]string{"--plan", "docs/plans/gone.md"}, 3},
		{[]string{"--plan", "docs/plans/outside.md"}, 3},
		{[]string{"--plan", "docs/plans/no-reason.md"}, 3},
	} {
		t.Run(fmt.Sprint(tc.args), func(t *testing.T) {
			if code, out, errs := run(t, o, append([]string{"--root", root}, tc.args...)...); code != tc.want || errs != "" {
				t.Errorf("exit %d, want %d: %q %q", code, tc.want, out, errs)
			}
		})
	}
	git(t, root, "add", "docs/specs/ok.md", "docs/plans/no-line.md")
	if code, out, _ := run(t, o, "--root", root, "--staged"); code != 3 || !strings.Contains(out, "docs/plans/no-line.md: note: ") {
		t.Errorf("--staged with an unchecked plan: exit %d, want 3: %q", code, out)
	}
	git(t, root, "add", "docs/specs/bad.md")
	if code, out, _ := run(t, o, "--root", root, "--staged"); code != 1 {
		t.Errorf("--staged with a finding beside it: exit %d, want 1: %q", code, out)
	}
	// SPEC-08 is no rule of a project without a UI, so there is nothing that was not checked.
	put(t, root, "buenzli.toml", "[spec]\nui = false\n")
	if code, out, errs := run(t, o, "--root", root, "--plan", "docs/plans/no-line.md"); code != 0 || errs != "" {
		t.Errorf("ui = false: exit %d, want 0: %q %q", code, out, errs)
	}
}

// A run that ends before its files are read is no clean run.
func TestExitCodeOfACancelledRun(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", planSpec)
	put(t, root, "docs/plans/p.md", planDoc(goodTasks))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, args := range [][]string{{"docs/specs/a.md"}, {"--plan", "docs/plans/p.md"}} {
		var out, errs bytes.Buffer
		if code := o.Main(ctx, append([]string{"--root", root}, args...), &out, &errs); code != 3 {
			t.Errorf("%v, cancelled: exit %d, want 3: %q %q", args, code, out.String(), errs.String())
		}
	}
}

func TestStagedCLI(t *testing.T) {
	o := setup(t)
	root := repo(t)
	put(t, root, "docs/specs/a.md", okSpec)
	put(t, root, "lib/x.ex", "x\n")
	git(t, root, "add", ".")
	code, out, _ := run(t, o, "--root", root, "--staged")
	if code != 1 || !strings.Contains(out, "docs/specs/a.md:1: SPEC-09: ") || !strings.Contains(out, "lib/x.ex") {
		t.Fatalf("%d %q", code, out)
	}
	git(t, root, "rm", "-q", "--cached", "lib/x.ex")
	if code, out, _ := run(t, o, "--root", root, "--staged"); code != 0 || out != "" {
		t.Fatalf("%d %q", code, out)
	}
	put(t, root, "buenzli.toml", "[spec]\nspecs = []\n")
	if code, _, errs := run(t, o, "--root", root, "--staged"); code != 2 || !strings.Contains(errs, "buenzli.toml") {
		t.Fatalf("bad config: %d %q", code, errs)
	}
	put(t, root, "buenzli.toml", "[spec]\nformat = 1\n")
	if code, _, errs := run(t, o, "--root", root, "--staged"); code != 2 || !strings.Contains(errs, "[spec] choice") {
		t.Fatalf("format without choice: %d %q", code, errs)
	}
	if code, _, _ := run(t, o, "--root", t.TempDir(), "--staged"); code != 2 {
		t.Fatalf("not a repository must be exit 2, got %d", code)
	}
}

// A Mix root in a subfolder of the Git root, the command run from there without --root: the
// working folder is a detection start (the spec lives elsewhere in the repository).
func TestWorkingFolderIsDetectionStart(t *testing.T) {
	o := setup(t)
	root := repo(t)
	o.Stacks["fake.mixfile"] = func(_ context.Context, start, _ string) (string, error) {
		if _, err := os.Stat(filepath.Join(start, "mix.exs")); err == nil {
			return start, nil
		}
		return "", nil
	}
	useResolver(o, "fake", "fake.mixfile", fakeResolver{})
	put(t, root, "backend/mix.exs", "x\n")
	put(t, root, "docs/specs/a.md", "## Screens, actors and data flow\n\n"+
		"| Flow | Screen (new/existing) | Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) | Reference module, difference |\n"+
		"|---|---|---|---|---|---|---|---|\n"+
		"| f | `Mod.Gone` | r | a | x | x | x | x |\n")
	t.Chdir(filepath.Join(root, "backend"))
	code, out, _ := run(t, o, "../docs/specs/a.md")
	if code != 1 || !strings.Contains(out, "SPEC-02") || !strings.Contains(out, "Mod.Gone") {
		t.Fatalf("resolver did not run from the working folder: %d %q", code, out)
	}
}

func TestStagedCLIFromSubfolderCwd(t *testing.T) {
	o := setup(t)
	top := repo(t)
	put(t, top, "docs/specs/a.md", okSpec)
	put(t, top, "backend/lib/x.ex", "x\n")
	git(t, top, "add", ".")
	t.Chdir(filepath.Join(top, "backend"))
	code, out, _ := run(t, o, "--root", filepath.Join(top, "backend"), "--staged")
	if code != 1 || !strings.Contains(out, "docs/specs/a.md:1: SPEC-09: ") || !strings.Contains(out, "backend/lib/x.ex") {
		t.Fatalf("%d %q", code, out)
	}
}

type rootRecorder struct {
	fakeResolver
	roots *[]string
}

func (r rootRecorder) Resolve(ctx context.Context, root string, n Name) (bool, error) {
	*r.roots = append(*r.roots, root)
	return r.fakeResolver.Resolve(ctx, root, n)
}

const monorepoSpec = "## Screens, actors and data flow\n\n" + header + sep +
	"| Reserve | `Mod.Gone` | r | a | y | y | z | none |\n"

// mixfileOptions are setup's tables with the detector fake.mixfile (a mix.exs in the start) and res
// as the fake stack's one resolver.
func mixfileOptions(t *testing.T, res Resolver) *Options {
	t.Helper()
	o := setup(t)
	o.Stacks["fake.mixfile"] = func(_ context.Context, start, _ string) (string, error) {
		if _, err := os.Stat(filepath.Join(start, "mix.exs")); err == nil {
			return start, nil
		}
		return "", nil
	}
	useResolver(o, "fake", "fake.mixfile", res)
	return o
}

func TestCLIMonorepoSpecAtTopMixBelow(t *testing.T) {
	var roots []string
	o := mixfileOptions(t, rootRecorder{roots: &roots})
	top := t.TempDir()
	put(t, top, "backend/mix.exs", "x\n")
	put(t, top, "docs/specs/s.md", monorepoSpec)
	t.Chdir(top)
	code, out, _ := run(t, o, "--root", top, "docs/specs/s.md")
	if code != 1 || !strings.Contains(out, "SPEC-02") || strings.Contains(out, "not checked") {
		t.Fatalf("SPEC-02 runs against backend/: %d %q", code, out)
	}
	if len(roots) == 0 || roots[0] != filepath.Join(top, "backend") {
		t.Fatalf("resolver root: %v", roots)
	}
}

func TestCLIMonorepoTwoSameStackChildrenAreAmbiguous(t *testing.T) {
	var roots []string
	o := mixfileOptions(t, rootRecorder{roots: &roots})
	top := t.TempDir()
	put(t, top, "admin/mix.exs", "x\n")
	put(t, top, "backend/mix.exs", "x\n")
	put(t, top, "docs/specs/s.md", monorepoSpec)
	t.Chdir(top)
	code, out, _ := run(t, o, "--root", top, "docs/specs/s.md")
	if code != 0 || out != "docs/specs/s.md: note: SPEC-02 not checked: no resolver for the stacks present\n" || len(roots) != 0 {
		t.Fatalf("ambiguous roots are a note: %d %q %v", code, out, roots)
	}
}

func TestDetectStacksDepthOneSkipList(t *testing.T) {
	o := mixfileOptions(t, fakeResolver{})
	top := t.TempDir()
	for _, d := range []string{"deps", "_build", "node_modules", ".hidden"} {
		put(t, top, d+"/mix.exs", "x\n")
	}
	put(t, top, "file.txt", "x\n")
	if got := o.detectStacks(context.Background(), []string{top}, top); len(got) != 0 {
		t.Fatalf("skipped folders found a stack: %v", got)
	}
	put(t, top, "app/mix.exs", "x\n")
	if got := o.detectStacks(context.Background(), []string{top}, top); len(got) != 1 || got[0].Root != filepath.Join(top, "app") {
		t.Fatalf("%v", got)
	}
}

func TestDetectStacksStartWinsOverChildren(t *testing.T) {
	o := mixfileOptions(t, fakeResolver{})
	top := t.TempDir()
	put(t, top, "mix.exs", "x\n")
	put(t, top, "admin/mix.exs", "x\n")
	put(t, top, "backend/mix.exs", "x\n")
	got := o.detectStacks(context.Background(), []string{top}, top)
	if len(got) != 1 || got[0].Root != top {
		t.Fatalf("a start that finds a stack skips the child pass: %v", got)
	}
}

func TestCLIPlanNoUI(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	put(t, root, "docs/specs/a.md", noUISpec)
	put(t, root, "docs/plans/p.md", planDoc("### Task 1: x\n"))
	put(t, root, "buenzli.toml", "[spec]\nui = false\n")
	if code, out, errs := run(t, o, "--root", root, "--plan", "docs/plans/p.md"); code != 0 || out != "" || errs != "" {
		t.Errorf("spec-check --plan (ui = false) = %d, %q, %q; want 0, no output", code, out, errs)
	}
	put(t, root, "buenzli.toml", "[spec]\nui = \"no\"\n")
	if code, _, errs := run(t, o, "--root", root, "--plan", "docs/plans/p.md"); code != 2 || !strings.Contains(errs, "ui must be true or false") {
		t.Errorf("spec-check --plan (ui = \"no\") = %d, %q; want 2", code, errs)
	}
}

// A root given under another spelling than the plan's still holds the plan.
func TestPlanBelowRootOfOtherSpelling(t *testing.T) {
	root := t.TempDir()
	plan := filepath.Join(root, "docs", "plans", "a.md")
	if err := os.MkdirAll(filepath.Dir(plan), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan, []byte("# a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if code, _, errs := run(t, &Options{}, "--root", link, "--plan", plan); strings.Contains(errs, "outside the root") {
		t.Errorf("exit %d: %s", code, errs)
	}
}

// The finding names the spec from the root, however the root is spelled; a spec outside the root
// is named relative to it.
func TestSpecRelFromRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	put(t, root, "docs/specs/bad.md", "# no section\n")
	put(t, base, "out/bad.md", "# no section\n")
	link := filepath.Join(base, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	for _, c := range []struct{ name, root, spec, want string }{
		{"root through a link", link, filepath.Join(root, "docs", "specs", "bad.md"), "docs/specs/bad.md:"},
		{"outside the root", root, filepath.Join(base, "out", "bad.md"), "../out/bad.md:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if code, out, _ := run(t, setup(t), "--root", c.root, c.spec); code != 1 || !strings.HasPrefix(out, c.want) {
				t.Errorf("spec-check --root %s %s = %d, %q, want 1 and a finding at %q", c.root, c.spec, code, out, c.want)
			}
		})
	}
}
