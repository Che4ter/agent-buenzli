package docs

import (
	"os/exec"
	"testing"
)

// TestIgnoredDocsAreNotRead: a folder Git ignores below docs/ is not there in CI either.
func TestIgnoredDocsAreNotRead(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/node_modules/pkg/README.md", "# no status line\n")
	put(t, root, "docs/draft.md", "# no status line\n")
	if len(check(t, root)) == 0 {
		t.Fatal("outside Git the files are read")
	}
	put(t, root, ".gitignore", "node_modules/\ndraft.md\n")
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	none(t, check(t, root))
	put(t, root, ".gitignore", "docs/\n") // the docs folder itself: private docs are still docs
	if len(check(t, root)) == 0 {
		t.Error("an ignored docs folder is not read")
	}
}
