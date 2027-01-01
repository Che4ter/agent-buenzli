package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/buildinputs"
)

// TestPlaybookCommitInHook: the commit of the temporary playbook goes into its own repository, also
// when ruleload runs in a git hook of a linked worktree, whose variables name the user's repository.
func TestPlaybookCommitInHook(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	top := t.TempDir()
	user, wt, playbook := filepath.Join(top, "user"), filepath.Join(top, "wt"), filepath.Join(top, "playbook")
	for _, dir := range []string{user, playbook} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte(dir), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		cmd.Dir = user
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "base")
	git("add", "-A")
	git("commit", "-q", "-m", "own")
	git("worktree", "add", "-q", "-b", "topic", wt)
	state := func() string {
		t.Helper()
		return git("for-each-ref") + git("count-objects", "-v")
	}
	before := state()

	t.Run("hook", func(t *testing.T) {
		admin := filepath.Join(user, ".git", "worktrees", "wt")
		t.Setenv("GIT_DIR", admin)
		t.Setenv("GIT_INDEX_FILE", filepath.Join(admin, "index"))
		sha, err := commitAll(t.Context(), playbook)
		if err != nil {
			t.Fatalf("commitAll: %v", err)
		}
		head, err := os.ReadFile(filepath.Join(playbook, ".git", "HEAD"))
		if err != nil {
			t.Fatalf("the playbook has no repository of its own: %v", err)
		}
		ref := strings.TrimSpace(strings.TrimPrefix(string(head), "ref: "))
		tip, err := os.ReadFile(filepath.Join(playbook, ".git", filepath.FromSlash(ref)))
		if got := strings.TrimSpace(string(tip)); err != nil || got != sha {
			t.Errorf("commitAll = %q, want the playbook's own commit %q (%v)", sha, got, err)
		}
	})
	if after := state(); after != before {
		t.Errorf("the user's repository changed: got\n%swant\n%s", after, before)
	}
}

// moduleTree is a playbook tree of one stack with modules: two core files (core-a.md loads on the
// stack's sources), a rule file and a module file on the same paths.
func moduleTree(t *testing.T, stack, row, src string) string {
	t.Helper()
	tree := t.TempDir()
	rule := func(body string) string { return "---\npaths:\n  - \"" + src + "\"\n---\n\n" + body + "\n" }
	for name, text := range map[string]string{
		"core/rules/README.md": "# core rules\n\n## Globs per stack\n\n| Stack | `core-a.md` |\n|---|---|\n| " + row +
			" | `" + src + "` |\n",
		"core/rules/core-a.md":                   "---\npaths:\n  - \"**/*\"\n---\n\ncore rule\n",
		"stacks/" + stack + "/rules/code.md":     rule("a rule of the stack"),
		"stacks/" + stack + "/modules/README.md": "# modules\n",
		"stacks/" + stack + "/modules/extra.md":  rule("a rule of a module, longer than the other"),
	} {
		p := filepath.Join(tree, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return tree
}

// playbookOutput is the stdout of `ruleload -playbook stack` on tree.
func playbookOutput(t *testing.T, stack, tree string, paths ...string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := buildinputs.Read(root); err != nil { // run builds the binary
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	args := append([]string{"-playbook", stack, "-tree", tree}, paths...)
	if err := run(t.Context(), args, &out, &errOut); err != nil {
		t.Fatalf("run(%q): %v: %s", args, err, errOut.String())
	}
	return out.String()
}

// TestRunPlaybookGo pins the whole output for Go: one line per path, every module taken.
func TestRunPlaybookGo(t *testing.T) {
	got := playbookOutput(t, "go", moduleTree(t, "go", "Go", "**/*.go"), "a.go", "README.md")
	const want = "a.go 819 819 819 core-a.md,go-code.md,go-extra.md\nREADME.md 0 0 0 \n"
	if got != want {
		t.Errorf("ruleload -playbook go = %q, want %q", got, want)
	}
}

// TestRunPlaybookWithoutModules: two lines per path, every module and then none (#rules).
func TestRunPlaybookWithoutModules(t *testing.T) {
	for stack, c := range map[string]struct{ row, glob, path, all, rules string }{
		"rust":   {"Rust", "**/*.rs", "src/lib.rs", "core-a.md,rust-code.md,rust-extra.md", "core-a.md,rust-code.md"},
		"elixir": {"Elixir", "lib/my_app/**", "lib/my_app/a.ex", "code.md,core-a.md,extra.md", "code.md,core-a.md"},
	} {
		t.Run(stack, func(t *testing.T) {
			got := strings.Fields(playbookOutput(t, stack, moduleTree(t, stack, c.row, c.glob), c.path))
			checkSets(t, got, []string{c.path, c.all, c.path + "#rules", c.rules})
		})
	}
}

// checkSets checks the fields of the two lines; want is the path and the files of each.
func checkSets(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != 10 {
		t.Fatalf("ruleload -playbook = %q, want two lines of five fields", got)
	}
	all, rules := got[:5], got[5:]
	names := []string{all[0], all[4], rules[0], rules[4]}
	if !slices.Equal(names, want) {
		t.Errorf("paths and files = %q, want %q", names, want)
	}
	for i := 1; i <= 3; i++ {
		a, aerr := strconv.Atoi(all[i])
		r, rerr := strconv.Atoi(rules[i])
		if aerr != nil || rerr != nil || r >= a {
			t.Errorf("column %d: #rules = %s, plain = %s, want smaller", i, rules[i], all[i])
		}
	}
}

// TestRustRuleBudget holds the budget of stacks/rust/README.md on the rule files of this tree: an
// edit of a source file with no module loads at most 24,000 characters, the digest included.
func TestRustRuleBudget(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	const budget = 24000
	for _, path := range []string{"src/lib.rs", "src/main.rs", "crates/app/src/main.rs"} {
		t.Run(path, func(t *testing.T) {
			for line := range strings.Lines(playbookOutput(t, "rust", root, path)) {
				f := strings.Fields(line) // path, bytes, UTF-16 units, characters, files
				if len(f) < 4 || f[0] != path+"#rules" {
					continue
				}
				if chars, err := strconv.Atoi(f[3]); err != nil || chars > budget {
					t.Errorf("an edit of %s loads %s characters (%v), want at most %d: shorten a rule it loads", path, f[3], err, budget)
				}
				return
			}
			t.Errorf("ruleload -playbook rust printed no line for %s#rules", path)
		})
	}
}
