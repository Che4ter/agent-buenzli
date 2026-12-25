package docs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
)

// testOptions are the options the binary passes: the byte cap setup.MaxFileBytes; the file cap is
// the check's (defaultCheckMaxFiles).
var testOptions = Options{MaxBytes: 1 << 20}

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
	if code := testOptions.Main(t.Context(), []string{"check", "--root", root}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
	if errOut.String() != "docs check: skipped symlink docs/README.md\n" {
		t.Errorf("stderr %q", errOut.String())
	}
}

func TestUsageNamesConfigErrors(t *testing.T) {
	if !strings.Contains(strings.Join(strings.Fields(Usage()), " "), "any error reading buenzli.toml (check)") {
		t.Errorf("Usage does not name config errors:\n%s", Usage())
	}
}

// A buenzli.toml that is not UTF-8 is a config error of docs check (exit 2, one stderr line) and
// an incomplete-scan note of the inventory, never a crash.
func TestUnreadableConfigIsAConfigError(t *testing.T) {
	root := formatOK(t)
	put(t, root, "buenzli.toml", "\xff")
	var out, errOut bytes.Buffer
	if code := testOptions.Main(t.Context(), []string{"check", "--root", root}, &out, &errOut); code != 2 ||
		errOut.String() != "buenzli docs check: UnicodeDecodeError: 'utf-8' codec can't decode byte 0xff in position 0: invalid start byte\n" {
		t.Errorf("check: exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := testOptions.Main(t.Context(), []string{"inventory", "--root", root, "--json"}, &out, &errOut); code != 0 ||
		!strings.Contains(out.String(), "UnicodeDecodeError") {
		t.Errorf("inventory: exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
}

// manyDocs writes n docs with a status line in the format under docs/notes/.
func manyDocs(t *testing.T, root string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		put(t, root, fmt.Sprintf("docs/notes/n%03d.md", i), "> **Status (2026-01-01):** current — note\n")
	}
}

// runInventory runs `docs inventory --json` with o and decodes its stdout.
func runInventory(t *testing.T, o Options, root string) (int, Inventory, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := o.Main(t.Context(), []string{"inventory", "--root", root, "--json"}, &out, &errOut)
	var inv Inventory
	if err := json.Unmarshal(out.Bytes(), &inv); err != nil {
		t.Fatalf("exit %d, stdout not JSON: %v\n%s\nstderr %q", code, err, out.String(), errOut.String())
	}
	return code, inv, errOut.String()
}

// With the binary's caps the inventory reads a 510-doc tree whole: exit 0, and the counts
// cover every doc.
func TestInventoryReadsTheWholeTreeAtTheCLICaps(t *testing.T) {
	root := t.TempDir()
	manyDocs(t, root, 510)
	code, inv, stderr := runInventory(t, testOptions, root)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if d := capability(t, inv, "status_lines").Detail; !strings.HasPrefix(d, "510 of 510 docs in the format") {
		t.Errorf("status_lines %q, want the counts over all 510 docs", d)
	}
	if len(inv.Docs) != 510 {
		t.Errorf("%d docs listed, want 510", len(inv.Docs))
	}
	for _, s := range inv.Skipped {
		if strings.Contains(s, "beyond the cap") {
			t.Errorf("skipped %q", s)
		}
	}
}

// Files left unread past the cap make the inventory exit 2 with the cause on stderr; the
// partial JSON is still printed (the files can be listed).
func TestInventoryPastTheCapIsExitTwo(t *testing.T) {
	root := t.TempDir()
	manyDocs(t, root, 510)
	o := testOptions
	o.checkMaxFiles = 200
	code, inv, stderr := runInventory(t, o, root)
	if code != 2 || stderr != "buenzli docs: the inventory is incomplete: 310 files beyond the cap of 200, not read\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if len(inv.Docs) != 200 {
		t.Errorf("%d docs listed, want 200 (the partial inventory)", len(inv.Docs))
	}
}

// One file past the cap is named in the singular.
func TestInventoryOneFilePastTheCap(t *testing.T) {
	root := t.TempDir()
	manyDocs(t, root, 4)
	o := testOptions
	o.checkMaxFiles = 3
	if code, _, stderr := runInventory(t, o, root); code != 2 ||
		stderr != "buenzli docs: the inventory is incomplete: 1 file beyond the cap of 3, not read\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

// Specs under docs/superpowers/specs/ and plans under docs/superpowers/plans/, no
// buenzli.toml. Read whole, the default globs find the specs. Capped, the plans fill the cap
// first (keepFirst keeps the first paths in path order, and plans sorts before specs): the
// inventory exits 2 instead of reporting "no specs folder under docs/" as a result.
func TestInventoryDefaultSpecFolders(t *testing.T) {
	root := t.TempDir()
	for i := 1; i <= 3; i++ {
		put(t, root, fmt.Sprintf("docs/superpowers/plans/2026-01-0%d-plan.md", i), "# Plan\n")
	}
	for i := 1; i <= 2; i++ {
		put(t, root, fmt.Sprintf("docs/superpowers/specs/2026-01-0%d-spec.md", i), "# Spec\n")
	}
	code, inv, stderr := runInventory(t, testOptions, root)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if c := capability(t, inv, "specs"); c.State != Present || c.Detail != "docs/superpowers/specs: 2 specs, 2 dated" {
		t.Errorf("specs %+v, want present in docs/superpowers/specs", c)
	}
	o := testOptions
	o.checkMaxFiles = 3
	code, _, stderr = runInventory(t, o, root)
	if code != 2 || stderr != "buenzli docs: the inventory is incomplete: 2 files beyond the cap of 3, not read\n" {
		t.Fatalf("capped: exit %d, stderr %q", code, stderr)
	}
}

// The usage names the inventory's file cap, the check's.
func TestUsageNamesTheInventoryCap(t *testing.T) {
	want := fmt.Sprintf("past the file cap of %d", defaultCheckMaxFiles)
	if !strings.Contains(strings.Join(strings.Fields(Usage()), " "), want) {
		t.Errorf("Usage lacks %q:\n%s", want, Usage())
	}
}

// TestUsageLinksTheFormatOnce: one plain URL, at the binary's tag.
func TestUsageLinksTheFormatOnce(t *testing.T) {
	want := "https://github.com/Che4ter/agent-buenzli/blob/v" + version.String() + "/core/docs-approach/README.md"
	if got := Usage(); strings.Count(got, "https://") != 1 || !strings.Contains(got, " "+want+"\n") || strings.Contains(got, "](") {
		t.Errorf("Usage() = %q, want the one plain URL %s", got, want)
	}
}
