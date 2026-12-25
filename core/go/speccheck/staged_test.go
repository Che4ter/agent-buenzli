package speccheck

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

// hermeticGit gives every git call of the test no global or system configuration (so no identity
// either): a test that needs one must pass it, as on a CI runner, never inherit the developer's.
func hermeticGit(t *testing.T) {
	t.Helper()
	empty := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func git(t *testing.T, root string, args ...string) {
	t.Helper()
	hermeticGit(t)
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func repo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	git(t, root, "init", "-q")
	put(t, root, "README.md", "x\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "init")
	return root
}

const okSpec = "Screens, actors and data flow: not applicable: a refactor\n"

func staged(t *testing.T, root string) ([]Finding, []Note) {
	t.Helper()
	o := setup(t)
	g, err := LoadGlobs(root)
	if err != nil {
		t.Fatal(err)
	}
	f, n, err := o.CheckStaged(context.Background(), root, g)
	if err != nil {
		t.Fatal(err)
	}
	return f, n
}

// stagedAt is staged with root a subfolder of the repository.
func stagedAt(t *testing.T, top, sub string) ([]Finding, []Note) {
	t.Helper()
	o := setup(t)
	root := filepath.Join(top, sub)
	g, err := LoadGlobs(root)
	if err != nil {
		t.Fatal(err)
	}
	f, n, err := o.CheckStaged(context.Background(), root, g)
	if err != nil {
		t.Fatal(err)
	}
	return f, n
}

func TestStagedSpecWithCode(t *testing.T) {
	root := repo(t)
	put(t, root, "docs/superpowers/specs/a.md", okSpec)
	put(t, root, "lib/x.ex", "defmodule X do\nend\n")
	git(t, root, "add", ".")
	f, _ := staged(t, root)
	if len(f) != 1 || f[0].Rule != "SPEC-09" || !strings.Contains(f[0].Text, "lib/x.ex") || f[0].Rel != "docs/superpowers/specs/a.md" {
		t.Fatalf("%s", texts(f))
	}
}

func TestStagedSpecWithAllowed(t *testing.T) {
	root := repo(t)
	put(t, root, "docs/superpowers/specs/a.md", okSpec)
	put(t, root, "docs/x.md", "x\n")
	put(t, root, "test/fixtures/y", "y\n")
	put(t, root, "core/go/testdata/z.txt", "z\n")
	git(t, root, "add", ".")
	if f, n := staged(t, root); len(f) != 0 {
		t.Fatalf("%s %v", texts(f), n)
	}
}

func TestStagedNoSpecNoGate(t *testing.T) {
	root := repo(t)
	put(t, root, "lib/x.ex", "x\n")
	git(t, root, "add", ".")
	if f, _ := staged(t, root); len(f) != 0 {
		t.Fatalf("%s", texts(f))
	}
}

func TestStagedDeleteIgnored(t *testing.T) {
	root := repo(t)
	put(t, root, "docs/specs/a.md", okSpec)
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "spec")
	git(t, root, "rm", "-q", "docs/specs/a.md")
	put(t, root, "lib/x.ex", "x\n")
	git(t, root, "add", ".")
	if f, n := staged(t, root); len(f) != 0 {
		t.Fatalf("%s %v", texts(f), n)
	}
}

func TestStagedRenameCountsAsAdd(t *testing.T) {
	root := repo(t)
	put(t, root, "docs/specs/a.md", okSpec+strings.Repeat("filler line of text\n", 20))
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "spec")
	git(t, root, "mv", "docs/specs/a.md", "docs/specs/b.md")
	put(t, root, "lib/x.ex", "x\n")
	git(t, root, "add", ".")
	f, _ := staged(t, root)
	if len(f) != 1 || f[0].Rule != "SPEC-09" || f[0].Rel != "docs/specs/b.md" || !strings.Contains(f[0].Text, "lib/x.ex") {
		t.Fatalf("%s", texts(f))
	}
}

func TestStagedReadsIndexNotWorktree(t *testing.T) {
	root := repo(t)
	put(t, root, "docs/specs/a.md", "# no section\n") // the index holds a bad spec
	git(t, root, "add", ".")
	put(t, root, "docs/specs/a.md", okSpec) // the worktree holds a good one
	f, _ := staged(t, root)
	if len(f) != 1 || f[0].Rule != "SPEC-01" {
		t.Fatalf("index is bad: %s", texts(f))
	}
	put(t, root, "docs/specs/a.md", "# no section\n")
	git(t, root, "add", ".")
	put(t, root, "docs/specs/a.md", okSpec)
	git(t, root, "add", ".")
	put(t, root, "docs/specs/a.md", "# no section\n") // now the worktree is bad, the index good
	if f, _ := staged(t, root); len(f) != 0 {
		t.Fatalf("index is good: %s", texts(f))
	}
}

func TestStagedChecksPlanAgainstStagedSpec(t *testing.T) {
	root := repo(t)
	put(t, root, "docs/specs/a.md", planSpec)
	put(t, root, "docs/plans/p.md", planDoc("### Task 1: A\n\nFlow: Librarian lists loans (trace: T; query-count: C)\n"))
	git(t, root, "add", ".")
	f, _ := staged(t, root)
	if len(f) != 1 || f[0].Rule != "SPEC-08" || !strings.Contains(f[0].Text, "Guest reserves a book") {
		t.Fatalf("%s", texts(f))
	}
}

func TestStagedCustomGlobs(t *testing.T) {
	root := repo(t)
	put(t, root, "buenzli.toml", "repo = \"/x\"\nref = \"v1\"\nstacks = [\"android\"]\n[spec]\nspecs = [\"specs/*.md\"]\ngate_allow = [\"specs/**\", \"notes/**\"]\n")
	put(t, root, "specs/a.md", okSpec)
	put(t, root, "notes/n.md", "n\n")
	git(t, root, "add", ".")
	f, _ := staged(t, root)
	// buenzli.toml itself is outside the allow-list
	if len(f) != 1 || !strings.Contains(f[0].Text, "buenzli.toml") {
		t.Fatalf("%s", texts(f))
	}
}

func TestStagedNotARepo(t *testing.T) {
	o := setup(t)
	root := t.TempDir()
	if _, _, err := o.CheckStaged(context.Background(), root, Globs{Specs: []string{"*.md"}}); err == nil {
		t.Fatal("want an error outside a repository")
	}
	_ = os.Remove(root)
}

func TestLoadGlobs(t *testing.T) {
	root := t.TempDir()
	g, err := LoadGlobs(root)
	if err != nil || strings.Join(g.Specs, ",") != "docs/**/specs/*.md" || strings.Join(g.Plans, ",") != "docs/**/plans/*.md" ||
		strings.Join(g.GateAllow, ",") != "docs/**,test/fixtures/**,**/testdata/**" {
		t.Fatalf("defaults: %+v %v", g, err)
	}
	put(t, root, "buenzli.toml", "repo = \"/x\"\nref = \"v1\"\nstacks = [\"android\"]\n")
	if g2, err := LoadGlobs(root); err != nil || g2.Specs[0] != g.Specs[0] {
		t.Fatalf("absent table: %+v %v", g2, err)
	}
	put(t, root, "buenzli.toml", "repo = \"/x\"\nref = \"v1\"\nstacks = [\"android\"]\n[spec]\nplans = [\"p/*.md\"]\n")
	if g3, err := LoadGlobs(root); err != nil || g3.Plans[0] != "p/*.md" || g3.Specs[0] != g.Specs[0] {
		t.Fatalf("partial: %+v %v", g3, err)
	}
	put(t, root, "buenzli.toml", "[spec]\nspecs = [\"only/*.md\"]\n") // no stacks, no repo
	if g4, err := LoadGlobs(root); err != nil || g4.Specs[0] != "only/*.md" {
		t.Fatalf("[spec]-only file: %+v %v", g4, err)
	}
	put(t, root, "buenzli.toml", "bogus = 1\n")
	if _, err := LoadGlobs(root); err == nil {
		t.Fatal("unknown top key must be an error")
	}
	put(t, root, "buenzli.toml", "repo = \"/x\"\nref = \"v1\"\nstacks = [\"android\"]\n[spec]\nspecs = []\n")
	if _, err := LoadGlobs(root); err == nil {
		t.Fatal("empty list must be an error")
	}
}

func TestStagedRootSubfolderSeesWholeCommit(t *testing.T) {
	top := repo(t)
	// the spec lives above the root (backend/), the code inside it
	put(t, top, "docs/specs/a.md", okSpec)
	put(t, top, "backend/lib/x.ex", "x\n")
	git(t, top, "add", ".")
	f, _ := stagedAt(t, top, "backend")
	if len(f) != 1 || f[0].Rule != "SPEC-09" || f[0].Rel != "docs/specs/a.md" || !strings.Contains(f[0].Text, "backend/lib/x.ex") {
		t.Fatalf("spec above root: %s", texts(f))
	}
	// the spec inside the root, the other change in a sibling folder
	git(t, top, "reset", "-q")
	put(t, top, "backend/docs/specs/b.md", okSpec)
	put(t, top, "frontend/x.js", "x\n")
	git(t, top, "add", "backend/docs", "frontend")
	f, _ = stagedAt(t, top, "backend")
	if len(f) != 1 || f[0].Rel != "backend/docs/specs/b.md" || !strings.Contains(texts(f), "frontend/x.js") {
		t.Fatalf("sibling folder: %s", texts(f))
	}
}

func TestStagedSubfolderReadsBlobsFromToplevel(t *testing.T) {
	top := repo(t)
	put(t, top, "docs/specs/a.md", "# no section\n")
	git(t, top, "add", ".")
	if err := os.MkdirAll(filepath.Join(top, "backend"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, _ := stagedAt(t, top, "backend")
	if len(f) != 1 || f[0].Rule != "SPEC-01" || f[0].Rel != "docs/specs/a.md" {
		t.Fatalf("%s", texts(f))
	}
}

func TestStagedUnbornHead(t *testing.T) {
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	git(t, root, "init", "-q")
	put(t, root, "docs/specs/a.md", okSpec)
	put(t, root, "lib/x.ex", "x\n")
	git(t, root, "add", ".")
	f, _ := staged(t, root)
	if len(f) != 1 || f[0].Rule != "SPEC-09" || !strings.Contains(f[0].Text, "lib/x.ex") {
		t.Fatalf("%s", texts(f))
	}
	git(t, root, "rm", "-q", "--cached", "lib/x.ex")
	if f, _ := staged(t, root); len(f) != 0 {
		t.Fatalf("spec only: %s", texts(f))
	}
}

func TestStagedUsesGivenDetectionStart(t *testing.T) {
	o := setup(t)
	root := repo(t)
	o.Stacks["fake.mixfile"] = func(_ context.Context, start, _ string) (string, error) {
		if _, err := os.Stat(filepath.Join(start, "mix.exs")); err == nil {
			return start, nil
		}
		return "", nil
	}
	useResolver(o, "fake", "fake.mixfile", fakeResolver{})
	put(t, root, "services/backend/mix.exs", "x\n") // two folders down: the depth-1 pass does not see it
	put(t, root, "docs/specs/a.md", "## Screens, actors and data flow\n\n"+
		"| Flow | Screen (new/existing) | Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) | Reference module, difference |\n"+
		"|---|---|---|---|---|---|---|---|\n"+
		"| f | `Mod.Gone` | r | a | x | x | x | x |\n")
	git(t, root, "add", "docs")
	g, _ := LoadGlobs(root)
	f, _, err := o.CheckStaged(context.Background(), root, g)
	if err != nil || len(f) != 0 {
		t.Fatalf("without the start no stack is found: %s %v", texts(f), err)
	}
	f, _, err = o.CheckStaged(context.Background(), root, g, filepath.Join(root, "services", "backend"))
	if err != nil || len(f) != 1 || f[0].Rule != "SPEC-02" {
		t.Fatalf("with the working folder: %s %v", texts(f), err)
	}
}

func TestStagedLinkSpecLineRootSubfolder(t *testing.T) {
	top := repo(t)
	put(t, top, "app/docs/specs/s.md", planSpec)
	put(t, top, "app/docs/plans/p.md", planWithSpecLine("[design](../specs/s.md)", "### Task 1: A\n\nFlow: Librarian lists loans (trace: T; query-count: C)\n"))
	git(t, top, "add", ".")
	f, n := stagedAt(t, top, "app")
	if len(n) != 0 || len(f) != 1 || f[0].Rule != "SPEC-08" || !strings.Contains(f[0].Text, "Guest reserves a book") {
		t.Fatalf("the linked spec is checked: %s %v", texts(f), n)
	}
}

func TestStagedHistorySpecPasses(t *testing.T) {
	root := repo(t)
	put(t, root, "docs/specs/old.md", "> **Status (2026-01-01):** history — shipped in v0.4.0\nSpec review: approved\n\n# Old feature\n\nNo flow section.\n")
	git(t, root, "add", ".")
	f, n := staged(t, root)
	if len(f) != 0 || len(n) != 1 || n[0].Text != "skipped: history spec" {
		t.Fatalf("%s %v", texts(f), n)
	}
}

// TestLoadGlobsUnreadableConfig: a folder named buenzli.toml and a text that is not UTF-8 are an
// error with the defaults. The (%T) detail is replaced by a kind name in a later change.
func TestLoadGlobsUnreadableConfig(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "buenzli.toml"), 0o755); err != nil {
		t.Fatal(err)
	}
	g, err := LoadGlobs(root)
	if err == nil || err.Error() != "buenzli.toml: cannot be read (not_regular)" || g.Specs[0] != "docs/**/specs/*.md" {
		t.Errorf("folder: %+v %v", g, err)
	}
	root = t.TempDir()
	put(t, root, "buenzli.toml", "\xff")
	g, err = LoadGlobs(root)
	if err == nil || err.Error() != "buenzli.toml: cannot be read (decode)" || g.Specs[0] != "docs/**/specs/*.md" {
		t.Errorf("invalid UTF-8: %+v %v", g, err)
	}
}

// TestLoadGlobsKeepsKind: an unreadable buenzli.toml carries its real kind (decode for invalid UTF-8).
func TestLoadGlobsKeepsKind(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "buenzli.toml"), []byte("\xff"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadGlobs(root)
	if got := errkind.Of(err); got != errkind.Decode {
		t.Errorf("kind %q, want decode (%v)", got, err)
	}
}

func TestStagedNoUI(t *testing.T) {
	root := repo(t)
	put(t, root, "buenzli.toml", "[spec]\nui = false\n")
	put(t, root, "docs/specs/a.md", okSpec)
	put(t, root, "docs/specs/b.md", noUISpec)
	put(t, root, "docs/plans/p.md", planDoc("### Task 1: x\n"))
	git(t, root, "add", "docs")
	f, n := staged(t, root)
	if len(f) != 1 || f[0].Rel != "docs/specs/a.md" || f[0].Rule != "SPEC-10" || len(n) != 0 {
		t.Errorf("CheckStaged(ui = false) = %v, %v; want one SPEC-10 on docs/specs/a.md and no note", f, n)
	}
}

func TestStagedLinkedSubfolderRoot(t *testing.T) {
	top := repo(t)
	put(t, top, "backend/docs/specs/b.md", "# no section\n")
	git(t, top, "add", ".")
	dir := t.TempDir()
	for name, target := range map[string]string{"top": top, "sub": filepath.Join(top, "backend")} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skip("no symlinks here:", err)
		}
	}
	for _, c := range []struct{ name, root string }{
		{"through a link to the repository", filepath.Join(dir, "top", "backend")},
		{"a link to the subfolder", filepath.Join(dir, "sub")},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, prefix, err := gitToplevel(t.Context(), c.root)
			if err != nil || got != top || prefix != "backend" {
				t.Errorf("gitToplevel(%s) = %q, %q, %v, want %q, \"backend\"", c.root, got, prefix, err, top)
			}
		})
	}
}
