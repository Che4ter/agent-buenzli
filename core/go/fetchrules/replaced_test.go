package fetchrules

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const noteOf = "*(replaced by OWN-01 in `.claude/rules/own.md`: follow that one)*"

// replacing is a project with rules of the playbook and a rule file of its own.
func replacing(t *testing.T) (root string, read func(string) string) {
	t.Helper()
	repo, sha := playbookOf(t, map[string]string{
		"core/rules/README.md":           "## Globs per stack\n\n| Stack | `core-time.md` |\n|---|---|\n| Android | `**/*.kt` |\n",
		"core/rules/core-time.md":        "# Time\n\n- **TIME-01** clock\n",
		"stacks/android/rules/code.md":   "---\npaths:\n  - \"**/*.kt\"\n---\n# Code\n\n- **KT-01** one\n- **KT-02** two\n",
		"stacks/android/rules/digest.md": "# Digest\n\n1. All. (KT-02, KT-01)\n2. Time. (TIME-01)\n",
	})
	root = t.TempDir()
	writeCfg(t, root, "repo = \""+filepath.ToSlash(repo)+"\"\nref = \""+sha+"\"\nstacks = [\"android\"]\n")
	return root, func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, ".claude", "rules", name))
		if err != nil {
			t.Fatal(err)
		}
		_, body, _ := strings.Cut(string(data), "-->\n\n")
		return body
	}
}

// own writes the project's own rule file.
func own(t *testing.T, root, text string) {
	t.Helper()
	dir := filepath.Join(root, ".claude", "rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "own.md"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A rule that the project replaces says so where it is generated and where the digest cites it, and
// --check fails until the files say what the own rules say.
func TestReplacedRuleIsNoted(t *testing.T) {
	root, read := replacing(t)
	if code, _, errs := runMain(t, root); code != 0 {
		t.Fatalf("write = %d %q", code, errs)
	}
	plain := read("android-code.md") + read("android-digest.md") + read("core-time.md")
	own(t, root, "# Own\n\n- **OWN-01** other *(replaces KT-01, TIME-01)*\n")
	if code, out, _ := runMain(t, root, "--check"); code != 1 || !strings.Contains(out, "android-code.md") {
		t.Errorf("--check with a new own rule = %d %q, want 1 and the file", code, out)
	}
	if code, _, errs := runMain(t, root); code != 0 || errs != "" {
		t.Fatalf("write = %d %q, want 0 and no word", code, errs)
	}
	for name, want := range map[string]string{
		"android-code.md":   "# Code\n\n- **KT-01** " + noteOf + " one\n- **KT-02** two\n",
		"core-time.md":      "# Time\n\n- **TIME-01** " + noteOf + " clock\n",
		"android-digest.md": "# Digest\n\n1. All. (KT-02, KT-01) *(KT-01 replaced by OWN-01 in `.claude/rules/own.md`: follow that one)*\n2. Time. (TIME-01) *(TIME-01 replaced by OWN-01 in `.claude/rules/own.md`: follow that one)*\n",
	} {
		if got := read(name); got != want {
			t.Errorf("%s = %q\nwant %q", name, got, want)
		}
	}
	if code, out, errs := runMain(t, root, "--check"); code != 0 {
		t.Errorf("--check after the write = %d %q %q", code, out, errs)
	}
	own(t, root, "# Own\n\n- **OWN-01** Retired: no use. *(replaces KT-01, TIME-01)*\n")
	if code, _, errs := runMain(t, root); code != 0 {
		t.Fatalf("write = %d %q", code, errs)
	}
	if got := read("android-code.md") + read("android-digest.md") + read("core-time.md"); got != plain {
		t.Errorf("with the own rule retired = %q\nwant %q", got, plain)
	}
}

func TestTwoOwnRulesReplaceOne(t *testing.T) {
	root, read := replacing(t)
	own(t, root, "- **OWN-02** b *(replaces KT-01)*\n- **OWN-01** a *(replaces KT-01, KT-01)*\n")
	if code, _, errs := runMain(t, root); code != 0 {
		t.Fatalf("write = %d %q", code, errs)
	}
	want := "- **KT-01** *(replaced by OWN-02 in `.claude/rules/own.md`, OWN-01 in `.claude/rules/own.md`: follow that one)* one\n"
	if got := read("android-code.md"); !strings.Contains(got, want) {
		t.Errorf("android-code.md = %q, want it to hold %q", got, want)
	}
}

// An id that no generated file has is told, on a write and on a check, and stops neither.
func TestReplacedRuleThatNoFileHas(t *testing.T) {
	root, _ := replacing(t)
	own(t, root, "- **OWN-01** a *(replaces KT-99, KT-01)*\n")
	want := "warning: OWN-01 in `.claude/rules/own.md` replaces KT-99, which is in no generated rule file here\n"
	for _, args := range [][]string{nil, {"--check"}} {
		if code, _, errs := runMain(t, root, args...); code != 0 || errs != want {
			t.Errorf("run %q = %d %q, want 0 %q", args, code, errs, want)
		}
	}
}

func TestReplacedRuleNamedInCode(t *testing.T) {
	root, _ := replacing(t)
	own(t, root, "- **OWN-01** a *(replaces `KT-01`)*\n")
	want := "warning: OWN-01 in `.claude/rules/own.md` names what it replaces in backticks, where it is not read\n"
	if code, _, errs := runMain(t, root); code != 0 || errs != want {
		t.Errorf("run = %d %q, want 0 %q", code, errs, want)
	}
}

// Drift tells what somebody changed, not the notes that are still missing or no longer hold.
func TestDriftLeavesOutTheNotes(t *testing.T) {
	root, _ := replacing(t)
	if code, _, errs := runMain(t, root); code != 0 {
		t.Fatalf("write = %d %q", code, errs)
	}
	own(t, root, "- **OWN-01** a *(replaces KT-01)*\n")
	drift := func() []string {
		t.Helper()
		got, err := Options{}.Drift(t.Context(), WriteRequest{Root: root, RepoBase: root}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := drift(); got != nil {
		t.Errorf("Drift with notes missing = %q, want none", got)
	}
	file := filepath.Join(root, ".claude", "rules", "android-code.md")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(data, "by hand\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{".claude/rules/android-code.md"}, drift()); diff != "" {
		t.Errorf("Drift after an edit (-want +got):\n%s", diff)
	}
}

// An own rule file that cannot be read is told; the rules of the others are noted.
func TestOwnRulesThatCannotBeRead(t *testing.T) {
	root, read := replacing(t)
	own(t, root, "- **OWN-01** a *(replaces KT-01)*\n")
	if err := os.WriteFile(filepath.Join(root, ".claude", "rules", "big.md"), make([]byte, MaxReadBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runMain(t, root); code != 0 || !strings.HasPrefix(errs, "warning: which rules this project replaces is not known for every file: .claude/rules/big.md: ") {
		t.Errorf("run = %d %q, want 0 and the file", code, errs)
	}
	if got := read("android-code.md"); !strings.Contains(got, noteOf) {
		t.Errorf("android-code.md = %q, want the note", got)
	}
}

// In an Elixir project the overlay can hold the own rule; it is not noted itself, nor is another
// package's text.
func TestReplacedRuleInAnElixirProject(t *testing.T) {
	p := newElixirProjectOf(t, map[string]string{
		"core/rules/README.md":            "## Globs per stack\n\n| Stack | `core-time.md` |\n|---|---|\n| Elixir | `lib/**` |\n",
		"core/rules/core-time.md":         "# Time\n",
		"stacks/elixir/rules/digest.md":   "# Digest\n\n1. One. (LV-01)\n",
		"stacks/elixir/rules/liveview.md": "---\npaths:\n  - \"lib/**\"\n---\n# LiveView\n\n- **LV-01** one\n",
	}, "[overrides.\"liveview.md\"]\nupstream = [\"phoenix:liveview\"]\n")
	p.write("deps/phoenix/usage-rules/liveview.md", "- **LV-01** theirs\n")
	p.write("rules/house/liveview.md", "- **OWN-01** ours *(replaces LV-01)*\n")
	if errs := p.written(); errs != "" {
		t.Errorf("stderr = %q, want none", errs)
	}
	const by = "replaced by OWN-01 in `rules/house/liveview.md`: follow that one)*"
	if got, want := p.read("liveview.md"), "- **LV-01** theirs\n\n# LiveView\n\n- **LV-01** *("+by+" one\n\n- **OWN-01** ours *(replaces LV-01)*\n"; !strings.HasSuffix(got, want) {
		t.Errorf("liveview.md = %q, want it to end with %q", got, want)
	}
	if got, want := p.read("digest.md"), "1. One. (LV-01) *(LV-01 "+by+"\n"; !strings.HasSuffix(got, want) {
		t.Errorf("digest.md = %q, want it to end with %q", got, want)
	}
}
