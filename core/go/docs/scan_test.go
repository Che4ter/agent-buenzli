package docs

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func scan(t *testing.T, root string) Inventory {
	t.Helper()
	inv, err := Scan(context.Background(), root, 200, 1<<20)
	if err != nil {
		t.Fatalf("Scan(%s): %v", root, err)
	}
	return inv
}

func capability(t *testing.T, inv Inventory, name string) Capability {
	t.Helper()
	for _, c := range inv.Capabilities {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no capability %q in %+v", name, inv.Capabilities)
	return Capability{}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasPrefixIn(items []string, prefix string) bool {
	for _, s := range items {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func TestCapabilityNames(t *testing.T) {
	inv := scan(t, "testdata/own-register")
	want := []string{"decision_log", "decision_index", "status_lines", "docs_index", "product_log", "specs", "guard", "architecture"}
	if len(inv.Capabilities) != len(want) {
		t.Fatalf("capabilities %+v, want %v", inv.Capabilities, want)
	}
	for i, c := range inv.Capabilities {
		if c.Name != want[i] {
			t.Errorf("capability %d = %q, want %q", i, c.Name, want[i])
		}
	}
}

// ownRegister is the own-register fixture plus what the test writes at run time: a record with a
// hyphen in its id and the product log (ids built here, so no fixture file carries them).
func ownRegister(t *testing.T) string {
	t.Helper()
	root := copyTree(t, "testdata/own-register", func(b []byte) []byte { return b })
	name := fmt.Sprintf("%s-%04d-late-entry.md", "DR", 7)
	writeFile(t, filepath.Join(root, "docs", "decisions", name),
		"# Late entry\n\n- **Status:** Decided\n- **Decided:** 2026-02-07\n")
	index := filepath.Join(root, "docs", "decisions", "INDEX.md")
	data, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, index, string(data)+fmt.Sprintf("- [Late entry](%s)\n", name))
	var log strings.Builder
	log.WriteString("> **Current** (as of 2026-03-01)\n\n# Product decisions\n\n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&log, "- **D%d.** Product entry %d, written for the test.\n", i, i)
	}
	writeFile(t, filepath.Join(root, "docs", "product", "decisions.md"), log.String())
	return root
}

func TestScanOwnRegister(t *testing.T) {
	inv := scan(t, ownRegister(t))
	if inv.Style != StyleOwn {
		t.Errorf("style %q, want own", inv.Style)
	}
	if c := capability(t, inv, "decision_log"); c.State != Equivalent {
		t.Errorf("decision_log %+v, want equivalent (own register)", c)
	}
	if c := capability(t, inv, "decision_index"); c.State != Equivalent {
		t.Errorf("decision_index %+v, want equivalent (INDEX.md links all)", c)
	}
	if c := capability(t, inv, "status_lines"); c.State != Equivalent {
		t.Errorf("status_lines %+v, want equivalent (own shape)", c)
	}
	if c := capability(t, inv, "product_log"); c.State != Present {
		t.Errorf("product_log %+v, want present", c)
	}
	type want struct {
		status, mapped string
		ok             bool
	}
	wants := map[string]want{
		"DR0001-queue-for-jobs.md":                    {"decided", "accepted", true},
		"DR0002-one-database.md":                      {"by-design", "accepted (+ category)", true},
		"DR0003-no-retries-on-import.md":              {"accepted-risk", "accepted (+ accepted-risk: true)", true},
		"DR0004-search-later.md":                      {"deferred", "proposed (+ Revisit if)", true},
		"DR0005-drop-the-cache.md":                    {"withdrawn", "rejected", true},
		"DR0006-second-region.md":                     {"parked", "proposed", false},
		fmt.Sprintf("%s-%04d-late-entry.md", "DR", 7): {"Decided", "accepted", true},
	}
	if len(inv.Records) != len(wants) {
		t.Fatalf("records %+v", inv.Records)
	}
	for _, r := range inv.Records {
		name := strings.TrimPrefix(r.Path, "docs/decisions/")
		w, ok := wants[name]
		if !ok {
			t.Errorf("unexpected record %+v", r)
			continue
		}
		if r.ID != strings.SplitN(name, "-", 3)[0] && r.ID != strings.Join(strings.SplitN(name, "-", 3)[:2], "-") {
			t.Errorf("record %s: id %q", name, r.ID)
		}
		if r.Status != w.status || r.MappedStatus != w.mapped || r.Mappable != w.ok {
			t.Errorf("record %+v, want %+v", r, w)
		}
	}
	if len(inv.OwnerList) != 1 || !strings.HasPrefix(inv.OwnerList[0], "docs/decisions/DR0006-second-region.md: status \"parked\"") {
		t.Errorf("owner list %q, want only the parked record", inv.OwnerList)
	}
	dest := map[string]string{
		"docs/decisions/DR0001-queue-for-jobs.md":                         "docs/decisions/0001-queue-for-jobs.md",
		"docs/decisions/" + fmt.Sprintf("%s-%04d-late-entry.md", "DR", 7): "docs/decisions/0007-late-entry.md",
		"docs/guide.md": "docs/guide.md",
	}
	for _, d := range inv.Docs {
		if w, ok := dest[d.Path]; ok && d.Destination != w {
			t.Errorf("%s: destination %q, want %q", d.Path, d.Destination, w)
		}
		if d.Path == "docs/guide.md" && d.Status != "own: current" {
			t.Errorf("guide status %q", d.Status)
		}
	}
	if !hasPrefixIn(inv.NotTouched, "docs/product/decisions.md:") {
		t.Errorf("not touched %q lacks the product log", inv.NotTouched)
	}
}

func TestScanMadrClose(t *testing.T) {
	inv := scan(t, "testdata/madr-close")
	if inv.Style != StyleClose {
		t.Errorf("style %q, want close", inv.Style)
	}
	for _, name := range []string{"decision_log", "decision_index", "status_lines", "docs_index", "architecture"} {
		t.Run(name, func(t *testing.T) {
			if c := capability(t, inv, name); c.State != Present {
				t.Errorf("%s %+v, want present", name, c)
			}
		})
	}
	if c := capability(t, inv, "status_lines"); !strings.Contains(c.Detail, "without a status line: docs/notes.md") {
		t.Errorf("status_lines detail %q does not list docs/notes.md", c.Detail)
	}
	found := false
	for _, d := range inv.Docs {
		if d.Path == "docs/notes.md" {
			found = d.Status == "none"
		}
	}
	if !found {
		t.Errorf("docs/notes.md not listed with status none: %+v", inv.Docs)
	}
	if len(inv.OwnerList) != 0 || len(inv.Skipped) != 0 {
		t.Errorf("owner list %q, skipped %q, want none", inv.OwnerList, inv.Skipped)
	}
}

func TestScanEmpty(t *testing.T) {
	inv := scan(t, "testdata/empty")
	if inv.Style != StyleNone {
		t.Errorf("style %q, want none", inv.Style)
	}
	for _, c := range inv.Capabilities {
		if c.State != Absent {
			t.Errorf("%+v, want absent", c)
		}
	}
}

func TestScanUnreadableRoot(t *testing.T) {
	if _, err := Scan(context.Background(), filepath.Join(t.TempDir(), "missing"), 200, 1<<20); err == nil {
		t.Error("missing root: no error")
	}
}

func TestScanCaps(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 205; i++ {
		writeFile(t, filepath.Join(root, "docs", "notes", "n"+strconv.Itoa(i)+".md"), "> **Status (2026-01-01):** current — note\n")
	}
	writeFile(t, filepath.Join(root, "docs", "aaa-big.md"), "> **Status (2026-01-01):** current — big\n"+strings.Repeat("x", 2048))
	inv, err := Scan(context.Background(), root, 200, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if !hasPrefixIn(inv.Skipped, "docs/aaa-big.md: over 1024 bytes") {
		t.Errorf("skipped %q lacks the big file", inv.Skipped)
	}
	if !slices.Contains(inv.Skipped, "6 more files beyond the cap of 200, not read") {
		t.Errorf("skipped %q lacks the one cap line (206 files, 200 listed)", inv.Skipped)
	}
	if c := capability(t, inv, "status_lines"); c.State != Present {
		t.Errorf("status_lines %+v: the read files still answer", c)
	}
}

func TestScanSymlinkOut(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.md"), "> **Status (2026-01-01):** current — outside\n")
	writeFile(t, filepath.Join(outside, "more", "a.md"), "> **Status (2026-01-01):** current — outside\n")
	writeFile(t, filepath.Join(root, "docs", "README.md"), "> **Status (2026-01-01):** current — index\n")
	if err := os.Symlink(filepath.Join(outside, "more"), filepath.Join(root, "docs", "shared")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(root, "docs", "secret.md")); err != nil {
		t.Fatal(err)
	}
	inv := scan(t, root)
	for _, want := range []string{"docs/shared: symlink to outside the root", "docs/secret.md: symlink to outside the root"} {
		if !hasPrefixIn(inv.Skipped, want) {
			t.Errorf("skipped %q lacks %q", inv.Skipped, want)
		}
	}
	for _, d := range inv.Docs {
		if d.Path != "docs/README.md" {
			t.Errorf("read through a symlink: %+v", d)
		}
	}
}

func TestScanDocsFolderSymlinkOut(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(outside, n+".md"), "> **Status (2026-01-01):** current — x\n")
	}
	if err := os.Symlink(outside, filepath.Join(root, "docs")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	inv := scan(t, root)
	if inv.Style != StyleNone || !hasPrefixIn(inv.Skipped, "docs: symlink to outside the root") || len(inv.Docs) != 0 {
		t.Errorf("style %q, skipped %q, docs %+v", inv.Style, inv.Skipped, inv.Docs)
	}
}

// copyTree copies a fixture, rewriting every .md file through conv.
func copyTree(t *testing.T, src string, conv func([]byte) []byte) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		writeFile(t, filepath.Join(dst, rel), string(conv(data)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestScanCRLFBOM(t *testing.T) {
	root := copyTree(t, "testdata/madr-close", func(b []byte) []byte {
		return append([]byte("\xef\xbb\xbf"), []byte(strings.ReplaceAll(string(b), "\n", "\r\n"))...)
	})
	inv := scan(t, root)
	if inv.Style != StyleClose {
		t.Errorf("style %q, want close", inv.Style)
	}
	if c := capability(t, inv, "decision_log"); c.State != Present || !strings.Contains(c.Detail, "3 with MADR front matter") {
		t.Errorf("decision_log %+v", c)
	}
	if c := capability(t, inv, "status_lines"); c.State != Present {
		t.Errorf("status_lines %+v", c)
	}
	for _, r := range inv.Records {
		if !r.Mappable || r.Status == "" {
			t.Errorf("record %+v", r)
		}
	}
	own := copyTree(t, ownRegister(t), func(b []byte) []byte {
		return append([]byte("\xef\xbb\xbf"), []byte(strings.ReplaceAll(string(b), "\n", "\r\n"))...)
	})
	if inv := scan(t, own); inv.Style != StyleOwn || capability(t, inv, "decision_log").State != Equivalent || len(inv.OwnerList) != 1 {
		t.Errorf("own register with CRLF and BOM: style %q, %+v, owner %q", inv.Style, inv.Capabilities, inv.OwnerList)
	}
}

func TestScanInvalidUTF8(t *testing.T) {
	root := copyTree(t, "testdata/madr-close", func(b []byte) []byte { return b })
	writeFile(t, filepath.Join(root, "docs", "broken.md"), "> **Status (2026-01-01):** current — \xff\xfe broken\n")
	inv := scan(t, root)
	if !hasPrefixIn(inv.Skipped, "docs/broken.md: not valid UTF-8") {
		t.Errorf("skipped %q lacks docs/broken.md", inv.Skipped)
	}
	for _, d := range inv.Docs {
		if d.Path == "docs/broken.md" && d.Status != "unread" {
			t.Errorf("broken.md status %q, want unread", d.Status)
		}
	}
}

func TestQuickMatchesScan(t *testing.T) {
	for _, root := range []string{ownRegister(t), "testdata/madr-close", "testdata/empty"} {
		t.Run(filepath.Base(root), func(t *testing.T) {
			q, err := Quick(context.Background(), root)
			if err != nil {
				t.Fatalf("Quick(%s): %v", root, err)
			}
			if s := scan(t, root).Style; q != s {
				t.Errorf("%s: Quick %q, Scan %q", root, q, s)
			}
		})
	}
}

func TestQuickCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Quick(ctx, "testdata/madr-close"); err == nil {
		t.Error("cancelled context: no error")
	}
}

func TestMapStatus(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"Decided", "accepted", true},
		{"accepted risk", "accepted (+ accepted-risk: true)", true},
		{"By design", "accepted (+ category)", true},
		{"decided (2026-01-01)", "accepted", true},
		{fmt.Sprintf("superseded by ADR-%d", 12), "proposed", false}, // too short for a record number
		{"superseded by " + adr(112), "superseded by " + adr(112), true},
		{" Superseded by " + dr(112) + " ", "superseded by " + adr(112), true},
		{"Superseded by " + dr(4), "superseded by " + adr(4), true},
		{"accepted; partly superseded by " + adr(112) + " (the Export part)", "accepted; partly superseded by " + adr(112) + " (the Export part)", true},
		{"Accepted, partially superseded by " + dr(7), "proposed", false},
		{"Accepted, partly superseded by " + dr(7), "proposed", false},
		{"superseded", "proposed", false},
		{"Accepted", "accepted", true},
		{"parked", "proposed", false},
		{"", "proposed", false},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			if got, ok := MapStatus(c.in); got != c.want || ok != c.ok {
				t.Errorf("MapStatus(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}

func dr(n int) string { return fmt.Sprintf("DR-%04d", n) }

// Past the cap the listing stores no path, counts the rest and says so in one line; each folder
// is read in chunks of at most maxFiles+1 entries.
func TestListDocsCapSummarises(t *testing.T) {
	const maxFiles = 5
	root := t.TempDir()
	for i := 0; i < maxFiles+3; i++ {
		dir := "docs"
		if i%2 == 1 {
			dir = "docs/notes"
		}
		writeFile(t, filepath.Join(root, filepath.FromSlash(dir), "n"+strconv.Itoa(i)+".md"), "> **Status (2026-01-01):** current — note\n")
	}
	inv, err := Scan(context.Background(), root, maxFiles, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var capLines []string
	for _, s := range inv.Skipped {
		if strings.Contains(s, "beyond the cap") {
			capLines = append(capLines, s)
		}
	}
	want := fmt.Sprintf("3 more files beyond the cap of %d, not read", maxFiles)
	if len(capLines) != 1 || capLines[0] != want {
		t.Errorf("cap lines %q, want exactly %q", capLines, want)
	}
	if len(inv.Docs) != maxFiles {
		t.Errorf("%d docs listed, want %d (the cap)", len(inv.Docs), maxFiles)
	}
	// the same listing, its folder reads observed
	var asked, largest int
	p := &probe{root: root, data: map[string][]byte{}, maxFiles: maxFiles, readDir: func(f *os.File, n int) ([]fs.DirEntry, error) {
		asked = max(asked, n)
		entries, err := f.ReadDir(n)
		largest = max(largest, len(entries))
		return entries, err
	}}
	if err := p.listDocs(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.overflow != 3 {
		t.Errorf("overflow %d, want 3", p.overflow)
	}
	if asked != maxFiles+1 || largest > maxFiles+1 {
		t.Errorf("folder reads asked %d entries (largest chunk %d), want %d", asked, largest, maxFiles+1)
	}
}

// closeTree writes 4 guides with a status line in the format and one MADR record: style close.
func closeTree(t *testing.T, root string) {
	t.Helper()
	for _, g := range []string{"a", "b", "c", "d"} {
		writeFile(t, filepath.Join(root, "docs", "guide-"+g+".md"), "> **Status (2026-01-01):** current — guide\n")
	}
	writeFile(t, filepath.Join(root, "docs", "decisions", "0001-queue.md"), "---\nstatus: accepted\ndate: 2026-01-01\n---\n# Queue\n")
}

func pngs(t *testing.T, root string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		writeFile(t, filepath.Join(root, "docs", "assets", fmt.Sprintf("img-%03d.png", i)), "png")
	}
}

// Files that are not Markdown (here a folder sorting before docs/decisions) neither push docs or
// records out of the listing nor count toward the cap line.
func TestScanAssetsDoNotCrowdOutDocs(t *testing.T) {
	const maxFiles = 20
	plain, assets := t.TempDir(), t.TempDir()
	closeTree(t, plain)
	closeTree(t, assets)
	pngs(t, assets, maxFiles+10)
	want, err := Scan(context.Background(), plain, maxFiles, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Scan(context.Background(), assets, maxFiles, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if want.Style != StyleClose || got.Style != want.Style || len(got.Records) != 1 || len(want.Records) != 1 {
		t.Errorf("with assets style %s, %d records; without %s, %d records; want close, 1", got.Style, len(got.Records), want.Style, len(want.Records))
	}
	for _, s := range got.Skipped {
		if strings.Contains(s, "beyond the cap") {
			t.Errorf("assets counted toward the cap: %q", s)
		}
	}
	if !slices.Contains(got.NotTouched, "docs/: 10 more files that are not Markdown") {
		t.Errorf("not touched %q lacks the count of the unlisted assets", got.NotTouched)
	}
}

func TestQuickAssetsDoNotCrowdOutDocs(t *testing.T) {
	root := t.TempDir()
	closeTree(t, root)
	pngs(t, root, quickFiles+10)
	if st, err := Quick(context.Background(), root); err != nil || st != StyleClose {
		t.Errorf("Quick = %s, %v; want close", st, err)
	}
}

// Past the cap a decision record is still listed, even when it sorts last.
func TestListDocsKeepsRecordsPastTheCap(t *testing.T) {
	const maxFiles = 5
	root := t.TempDir()
	for i := 0; i < maxFiles+3; i++ {
		writeFile(t, filepath.Join(root, "docs", "a-notes", "n"+strconv.Itoa(i)+".md"), "> **Status (2026-01-01):** current — note\n")
	}
	writeFile(t, filepath.Join(root, "docs", "decisions", "0001-queue.md"), "---\nstatus: accepted\ndate: 2026-01-01\n---\n# Queue\n")
	inv, err := Scan(context.Background(), root, maxFiles, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Records) != 1 || inv.Records[0].Path != "docs/decisions/0001-queue.md" {
		t.Errorf("records %+v, want the record past the cap", inv.Records)
	}
	if !slices.Contains(inv.Skipped, "4 more files beyond the cap of 5, not read") {
		t.Errorf("skipped %q", inv.Skipped)
	}
}
