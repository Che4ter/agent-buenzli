package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/buildinputs"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/pathrules"
)

// TestCodexRustEditBudget runs the Codex path rules hook on the Rust rule files of this tree, at
// their real sizes and its default budget: core-structure.md goes first. Once a module makes the
// edit too big, rust-security.md, last by name, is dropped first; with every module more files are
// only named, which files depends on the path.
func TestCodexRustEditBudget(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := buildinputs.Read(root); err != nil {
		t.Fatal(err)
	}
	bin, err := buenzliBinary(t.Context(), root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// A library file, which neither cli nor http-client matches, a file of cli and one of
	// http-client.
	const lib, binary, client = "src/lib.rs", "src/main.rs", "src/http/client.rs"
	security := []string{"rust-security.md"}
	for _, c := range []struct {
		name    string
		modules []string            // the opt-in modules the project takes
		named   map[string][]string // per edited path, the files the hook names instead of sending
	}{
		{name: "no module"},
		{name: "async", modules: []string{"async"},
			named: map[string][]string{lib: security, binary: security, client: security}},
		{name: "cli", modules: []string{"cli"}},
		{name: "http-client", modules: []string{"http-client"},
			named: map[string][]string{client: security}},
		{name: "library", modules: []string{"library"},
			named: map[string][]string{lib: security, binary: security, client: security}},
		{name: "every module", modules: []string{"async", "cli", "http-client", "library"},
			named: map[string][]string{
				lib:    {"rust-library.md", "rust-security.md"},
				binary: {"rust-errors.md", "rust-library.md", "rust-security.md"},
				client: {"rust-http-client.md", "rust-library.md", "rust-security.md"},
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tmp := t.TempDir()
			repo := filepath.Join(tmp, "playbook")
			for _, d := range playbookDirs("rust") {
				if err := copyTree(filepath.Join(root, d), filepath.Join(repo, d)); err != nil {
					t.Fatal(err)
				}
			}
			mods := filepath.Join(repo, "stacks", "rust", "modules")
			entries, err := os.ReadDir(mods)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if n := strings.TrimSuffix(e.Name(), ".md"); n != "README" && !slices.Contains(c.modules, n) {
					if err := os.Remove(filepath.Join(mods, e.Name())); err != nil {
						t.Fatal(err)
					}
				}
			}
			sha, err := commitAll(t.Context(), repo)
			if err != nil {
				t.Fatal(err)
			}
			proj := filepath.Join(tmp, "project")
			if err := writeModuleProject(t.Context(), bin, repo, sha, proj, "rust", setAll); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{lib, binary, client} {
				t.Run(path, func(t *testing.T) {
					ev := model.Event{Kind: model.PostEdit, Harness: "codex", Cwd: proj, Start: proj, Root: proj,
						Edits: []model.EditedFile{{Path: filepath.Join(proj, filepath.FromSlash(path)), ByDiff: true}}}
					got, err := pathrules.Handle(t.Context(), ev, model.HookEnv{Options: model.NewOptions(map[string]any{})})
					if err != nil {
						t.Fatal(err)
					}
					var sent, named []string
					for _, block := range got.Context {
						if rest, ok := strings.CutPrefix(block, "Path-scoped rule (.claude/rules/"); ok {
							name, _, _ := strings.Cut(rest, ")")
							sent = append(sent, name)
							continue
						}
						for line := range strings.SplitSeq(block, "\n") {
							name := strings.TrimPrefix(line, "Read .claude/rules/")
							named = append(named, strings.TrimSuffix(name, " before the next edit."))
						}
					}
					if len(sent) == 0 || sent[0] != "core-structure.md" {
						t.Errorf("sent = %q, want core-structure.md first", sent)
					}
					if !slices.Equal(named, c.named[path]) {
						t.Errorf("named = %q, want %q (sent %q)", named, c.named[path], sent)
					}
				})
			}
		})
	}
}
