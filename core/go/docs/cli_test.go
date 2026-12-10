package docs

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A symlinked docs index is not followed: one stderr note per skipped symlink, the exit code as
// without it.
func TestSymlinkedIndexNotesOnStderr(t *testing.T) {
	root := formatOK(t)
	put(t, root, "INDEX.md", readFixture(t, "docs/README.md"))
	index := filepath.Join(root, "docs/README.md")
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../INDEX.md", index); err != nil {
		t.Skip("no symlinks:", err)
	}
	var out, errOut bytes.Buffer
	if code := Main([]string{"check", "--root", root}, &out, &errOut, 200, 1<<20); code != 0 {
		t.Fatalf("exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
	if errOut.String() != "docs check: skipped symlink docs/README.md\n" {
		t.Errorf("stderr %q", errOut.String())
	}
}

func TestUsageNamesConfigErrors(t *testing.T) {
	if !strings.Contains(strings.Join(strings.Fields(Usage), " "), "any error reading buenzli.toml (check)") {
		t.Errorf("Usage does not name config errors:\n%s", Usage)
	}
}
