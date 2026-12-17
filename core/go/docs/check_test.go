package docs

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The repo's denylist refuses committed text with an ADR id or a product-log id; such text is
// built here at run time.
func adr(n int) string { return fmt.Sprintf("ADR-%04d", n) }

// formatOK copies testdata/format-ok into a temp folder and returns its root.
func formatOK(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := "testdata/format-ok"
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		dst := filepath.Join(root, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func put(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func record(status string, extra ...string) string {
	return "---\nstatus: " + status + "\ndate: 2026-03-01\ncategory: data\n" + strings.Join(extra, "") +
		"---\n\n# A record\n\nWritten for the test.\n"
}

func check(t *testing.T, root string) []Finding {
	t.Helper()
	got, err := Check(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// only asserts that the findings are exactly the given rule on the given path (and line, when
// line > 0).
func only(t *testing.T, got []Finding, rule, path string, line int) {
	t.Helper()
	if len(got) != 1 || got[0].Rule != rule || got[0].Path != path || (line > 0 && got[0].Line != line) {
		t.Fatalf("got %+v, want one %s finding on %s:%d", got, rule, path, line)
	}
}

func none(t *testing.T, got []Finding) {
	t.Helper()
	if len(got) != 0 {
		t.Fatalf("got %+v, want no finding", got)
	}
}

func TestCheckFormatOK(t *testing.T) {
	none(t, check(t, "testdata/format-ok"))
}

func TestCheckStatusLine(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/notes.md", "# Notes\n\nNo status line.\n")
	got := check(t, root)
	only(t, got, "status_line", "docs/notes.md", 1)
}

func TestCheckStatusLineCRLFBOM(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/roadmap.md", "\xef\xbb\xbf> **Status (2026-04-01):** current — the plan\r\n\r\n# Roadmap\r\n")
	none(t, check(t, root))
}

func TestCheckInvalidUTF8(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/roadmap.md", "> **Status (2026-04-01):** current — \xff\xfe\n")
	got := check(t, root)
	only(t, got, "status_line", "docs/roadmap.md", 0)
	if !strings.Contains(got[0].Message, "not valid UTF-8") {
		t.Errorf("message %q", got[0].Message)
	}
}

func TestCheckADRExemptFromStatusLine(t *testing.T) {
	// The format-ok records carry front matter and no status line; a history doc needs none.
	root := formatOK(t)
	put(t, root, "docs/history/old-plan.md", "# Old plan\n")
	none(t, check(t, root))
}

// The spec format is its own choice (core/process/rule-delivery.md section 5): specs and plans need the status line only
// when buenzli.toml records [spec] choice = "playbook".
func TestCheckSpecStatusLineFollowsTheSpecChoice(t *testing.T) {
	const noLine = "# Search filters\n\nNo status line.\n"
	for _, c := range []struct {
		name, config string
		finding      bool
	}{
		{"no config", "", false},
		{"no spec table", "[docs]\nchoice = \"playbook\"\nformat = 1\n", false},
		{"spec playbook", "[spec]\nchoice = \"playbook\"\nformat = 1\n", true},
		{"spec own", "[spec]\nchoice = \"own\"\nformat = 1\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := formatOK(t)
			put(t, root, "docs/specs/filters.md", noLine)
			put(t, root, "docs/superpowers/plans/filters.md", noLine)
			if c.config != "" {
				put(t, root, "buenzli.toml", c.config)
			}
			got := check(t, root)
			if !c.finding {
				none(t, got)
				return
			}
			if len(got) != 2 || got[0].Rule != "status_line" || got[0].Path != "docs/specs/filters.md" ||
				got[1].Rule != "status_line" || got[1].Path != "docs/superpowers/plans/filters.md" {
				t.Fatalf("got %+v, want status_line on the spec and the plan", got)
			}
		})
	}
}

// A spec split into a folder is not a spec file: it is held to the status line like any doc.
func TestCheckSpecSplitIntoAFolderNeedsAStatusLine(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/specs/filters/part-one.md", "# Part one\n")
	only(t, check(t, root), "status_line", "docs/specs/filters/part-one.md", 1)
}

// An invalid [spec] answer is exit 2 naming the key, like fetch-rules and spec-check.
func TestCheckInvalidSpecChoiceExit2(t *testing.T) {
	root := formatOK(t)
	put(t, root, "buenzli.toml", "[spec]\nchoice = \"mine\"\n")
	var out, errOut bytes.Buffer
	if code := testOptions.Main(t.Context(), []string{"check", "--root", root}, &out, &errOut); code != 2 {
		t.Fatalf("exit %d, want 2; err %q", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "[spec]") || !strings.Contains(errOut.String(), "choice") {
		t.Errorf("stderr %q does not name [spec] choice", errOut.String())
	}
}

// `format` without `choice` records no answer: exit 2 naming the missing key, in [spec] and [docs].
func TestCheckFormatWithoutChoiceExit2(t *testing.T) {
	for _, table := range []string{"spec", "docs"} {
		t.Run(table, func(t *testing.T) {
			root := formatOK(t)
			put(t, root, "buenzli.toml", "["+table+"]\nformat = 1\n")
			var out, errOut bytes.Buffer
			if code := testOptions.Main(t.Context(), []string{"check", "--root", root}, &out, &errOut); code != 2 {
				t.Fatalf("[%s]: exit %d, want 2; err %q", table, code, errOut.String())
			}
			if !strings.Contains(errOut.String(), "["+table+"] choice") {
				t.Errorf("stderr %q does not name [%s] choice", errOut.String(), table)
			}
		})
	}
}

func TestCheckIndexMissing(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/testing.md", "> **Status (2026-04-01):** current — tests\n")
	// A history doc and a spec need no row.
	put(t, root, "docs/old.md", "> **Status (2026-04-01):** history — moved\n")
	put(t, root, "docs/plans/p.md", "> **Status (2026-04-01):** current — building\n")
	only(t, check(t, root), "index_missing", "docs/testing.md", 1)
}

func TestCheckIndexMissingNoIndex(t *testing.T) {
	root := formatOK(t)
	os.Remove(filepath.Join(root, "docs/README.md"))
	only(t, check(t, root), "index_missing", "docs/README.md", 0)
}

func TestCheckDecisionIndexMissing(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/0005-later.md", record("proposed"))
	only(t, check(t, root), "index_missing", "docs/decisions/0005-later.md", 1)
}

func TestCheckDecisionIndexStatus(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/0004-search-later.md", record("rejected", "category: architecture\n"))
	only(t, check(t, root), "index_missing", "docs/decisions/0004-search-later.md", 2)
}

func TestCheckCategoryLegend(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/0004-search-later.md",
		"---\nstatus: proposed\ndate: 2026-02-04\ncategory: ops\n---\n\n# Search later\n")
	only(t, check(t, root), "index_missing", "docs/decisions/0004-search-later.md", 4)
}

func TestCheckIndexDead(t *testing.T) {
	root := formatOK(t)
	os.Remove(filepath.Join(root, "docs/conventions.md"))
	only(t, check(t, root), "index_dead", "docs/README.md", 8)
}

func TestCheckADRName(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/use-a-queue.md", record("accepted"))
	only(t, check(t, root), "adr_name", "docs/decisions/use-a-queue.md", 1)
}

func TestCheckADRTemplateCopy(t *testing.T) {
	// The index links the project's copy of the record template; it has placeholders, no number
	// and no status line.
	root := formatOK(t)
	tpl, err := os.ReadFile("../../templates/adr-template.md")
	if err != nil {
		t.Fatal(err)
	}
	_, copied, _ := strings.Cut(string(tpl), "\n\n")
	put(t, root, "docs/decisions/adr-template.md", copied)
	none(t, check(t, root))
}

func TestCheckNumberReused(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/0003-a.md", record("accepted"))
	put(t, root, "docs/decisions/0003-b.md", record("accepted"))
	put(t, root, "docs/decisions/README.md", readFixture(t, "docs/decisions/README.md")+
		"\n| [0003](0003-a.md) | A | data | accepted | 2026-03-01 |\n| [0003](0003-b.md) | B | data | accepted | 2026-03-01 |\n")
	only(t, check(t, root), "adr_number_reused", "docs/decisions/0003-b.md", 1)
}

func TestCheckGapAllowed(t *testing.T) {
	// format-ok has 0001, 0002 and 0004.
	none(t, check(t, "testdata/format-ok"))
}

func TestCheckFrontMatter(t *testing.T) {
	cases := map[string]string{
		"no front matter": "# Queue for jobs\n",
		"no date":         "---\nstatus: accepted\ncategory: architecture\n---\n",
		"no status":       "---\ndate: 2026-02-01\ncategory: architecture\n---\n",
		"bad date":        "---\nstatus: accepted\ndate: Feb 2026\ncategory: architecture\n---\n",
		"unknown status":  "---\nstatus: decided\ndate: 2026-02-01\ncategory: architecture\n---\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			root := formatOK(t)
			put(t, root, "docs/decisions/0001-queue-for-jobs.md", body)
			got := check(t, root)
			if !slices.ContainsFunc(got, func(f Finding) bool {
				return f.Rule == "adr_front_matter" && f.Path == "docs/decisions/0001-queue-for-jobs.md"
			}) {
				t.Fatalf("no adr_front_matter finding: %+v", got)
			}
		})
	}
}

func TestCheckSuperseded(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/0001-queue-for-jobs.md", record("superseded by "+adr(2), "category: architecture\n"))
	put(t, root, "docs/decisions/README.md", strings.Replace(readFixture(t, "docs/decisions/README.md"),
		"| architecture | accepted | 2026-02-01", "| architecture | superseded | 2026-03-01", 1))
	none(t, check(t, root))
	put(t, root, "docs/decisions/0001-queue-for-jobs.md", record("superseded by "+adr(9), "category: architecture\n"))
	only(t, check(t, root), "supersedes_missing", "docs/decisions/0001-queue-for-jobs.md", 2)
}

func TestCheckSupersededRowCitesTheSuccessor(t *testing.T) {
	// The superseded record's row names its successor in the status column; the successor's own
	// row is still the one its status is read from, whether rows link records or name their ids.
	root := formatOK(t)
	put(t, root, "docs/decisions/0001-queue-for-jobs.md", record("superseded by "+adr(2), "category: architecture\n"))
	linked := strings.Replace(readFixture(t, "docs/decisions/README.md"),
		"| architecture | accepted | 2026-02-01", "| architecture | superseded by "+adr(2)+" | 2026-03-01", 1)
	put(t, root, "docs/decisions/README.md", linked)
	none(t, check(t, root))
	byID := strings.NewReplacer("[0001](0001-queue-for-jobs.md)", adr(1), "[0002](0002-one-database.md)", adr(2),
		"[0004](0004-search-later.md)", adr(4)).Replace(linked)
	put(t, root, "docs/decisions/README.md", byID)
	none(t, check(t, root))
	// The status cell links the successor: the successor's row is still the one whose first cell
	// links it.
	linkedStatus := strings.Replace(linked, "superseded by "+adr(2), "superseded by ["+adr(2)+"](0002-one-database.md)", 1)
	put(t, root, "docs/decisions/README.md", linkedStatus)
	none(t, check(t, root))
}

func TestCheckRecordRowIdentity(t *testing.T) {
	// A row is the record's when its first cell links the record or holds its id (bold or code
	// markup tolerated); without such a row, a row naming the id in a later column.
	rows := map[string]string{
		"bold id":          "| **" + adr(1) + "** | Queue for jobs | architecture | accepted | 2026-02-01 |",
		"code id":          "| `" + adr(1) + "` | Queue for jobs | architecture | accepted | 2026-02-01 |",
		"id in a column":   "| Queue for jobs | " + adr(1) + " | architecture | accepted | 2026-02-01 |",
		"link in a column": "| Queue for jobs | [0001](0001-queue-for-jobs.md) | architecture | accepted | 2026-02-01 |",
	}
	for name, row := range rows {
		t.Run(name, func(t *testing.T) {
			root := formatOK(t)
			put(t, root, "docs/decisions/README.md", strings.Replace(readFixture(t, "docs/decisions/README.md"),
				"| [0001](0001-queue-for-jobs.md) | Queue for jobs | architecture | accepted | 2026-02-01 |", row, 1))
			none(t, check(t, root))
		})
	}
}

func TestCheckPartlySuperseded(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/0001-queue-for-jobs.md",
		record("accepted; partly superseded by "+adr(2)+" (retries)", "category: architecture\n"))
	none(t, check(t, root))
	put(t, root, "docs/decisions/0001-queue-for-jobs.md",
		record("accepted; partly superseded by "+adr(3)+" (retries)", "category: architecture\n"))
	only(t, check(t, root), "supersedes_missing", "docs/decisions/0001-queue-for-jobs.md", 2)
}

func TestCheckAmendment(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/0002-one-database.md", record("accepted")+
		"\n## Amendment (2026-03-02, the owner)\n\nA link added; the decision is unchanged.\n")
	none(t, check(t, root))
}

func TestCheckCitedID(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/roadmap.md", "> **Status (2026-04-01):** current — the plan\n\nSee "+adr(1)+".\n\nAnd "+adr(7)+".\n")
	only(t, check(t, root), "cited_id_missing", "docs/roadmap.md", 5)
}

func TestCheckCitedProductID(t *testing.T) {
	root := formatOK(t)
	log := "> **Status (2026-04-01):** current — product decisions\n\n" +
		fmt.Sprintf("### D%d — Dark mode (2026-01-01, owner)\n\n- **D%d.** Short labels.\n", 1, 2)
	put(t, root, "docs/product/decisions.md", log)
	put(t, root, "docs/README.md", readFixture(t, "docs/README.md")+"\n[product/decisions.md](product/decisions.md)\n")
	put(t, root, "docs/roadmap.md", fmt.Sprintf("> **Status (2026-04-01):** current — the plan\n\nAs D%d and D%d say.\n", 2, 5))
	only(t, check(t, root), "cited_id_missing", "docs/roadmap.md", 3)
}

func TestCheckSymlinkNotFollowed(t *testing.T) {
	root := formatOK(t)
	outside := filepath.Join(t.TempDir(), "secret.md")
	put(t, filepath.Dir(outside), "secret.md", "# outside\n")
	if err := os.Symlink(outside, filepath.Join(root, "docs/link.md")); err != nil {
		t.Skip("no symlinks:", err)
	}
	// Never followed, and no finding either: a link is not a doc the guard could vouch for, but
	// it is not a breach, or the guard stays red forever (inventory still lists it as skipped).
	none(t, check(t, root))
	if err := os.Symlink("../../README.md", filepath.Join(root, "docs/linked.md")); err != nil {
		t.Fatal(err)
	}
	none(t, check(t, root))
	inv, err := Scan(t.Context(), root, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, s := range inv.Skipped {
		if strings.Contains(s, "not followed") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("inventory skipped %v, want both links", inv.Skipped)
	}
}

// The own-register fixture, migrated by hand to its inventory
// destinations with front matter per the status map, passes docs check.
func TestCheckMigratedOwnRegisterPasses(t *testing.T) {
	root := t.TempDir()
	src := "testdata/own-register"
	inv, err := Scan(t.Context(), src, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	// The docs-migrate skill's extras: accepted-risk in the front matter, a deferred record's
	// "Revisit if" trigger under More Information in the body.
	extras := map[string]string{"DR0003": "accepted-risk: true\n"}
	moreInfo := map[string]string{"DR0004": "\n## More Information\n\nRevisit if the team grows.\n"}
	var rows []string
	for _, r := range inv.Records {
		dest, newID := recordDestination(r.Path)
		status := r.MappedStatus
		if i := strings.Index(status, " ("); i > 0 {
			status = status[:i]
		}
		if !r.Mappable {
			status = "proposed"
		}
		body, err := os.ReadFile(filepath.Join(src, filepath.FromSlash(r.Path)))
		if err != nil {
			t.Fatal(err)
		}
		fm := "---\nstatus: " + status + "\ndate: 2026-02-01\ncategory: Architecture\n" + extras[r.ID] + "---\n\n"
		put(t, root, dest, fm+string(body)+moreInfo[r.ID])
		rows = append(rows, fmt.Sprintf("- [%s](%s) %s", newID, path.Base(dest), status))
	}
	put(t, root, "docs/decisions/README.md", "> **Status (2026-03-01):** current — the decision index\n\n# Decisions\n\nLegend: category Architecture.\n\n"+strings.Join(rows, "\n")+"\n")
	put(t, root, "docs/README.md", "> **Status (2026-03-01):** current — the docs index\n\n- [Guide](guide.md)\n- [Decisions](decisions/README.md)\n")
	put(t, root, "docs/guide.md", "> **Status (2026-03-01):** current — the guide\n\n# Guide\n")
	none(t, check(t, root))
}

func TestCheckUnreadableRoot(t *testing.T) {
	if _, err := Check(t.Context(), "testdata/no-such-folder"); err == nil {
		t.Fatal("no error for a missing root")
	}
}

func readFixture(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata/format-ok", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCheckCLI(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := testOptions.Main(t.Context(), []string{"check", "--root", "testdata/format-ok"}, &out, &errOut); code != 0 || out.Len() != 0 {
		t.Fatalf("clean: exit %d, out %q, err %q", code, out.String(), errOut.String())
	}
	root := formatOK(t)
	put(t, root, "docs/notes.md", "# Notes\n")
	out.Reset()
	if code := testOptions.Main(t.Context(), []string{"check", "--root=" + root}, &out, &errOut); code != 1 {
		t.Fatalf("findings: exit %d", code)
	}
	want := "docs/notes.md:1: status_line: "
	// A doc without a status line is not known to be current: no index finding for it.
	if !strings.HasPrefix(out.String(), want) || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("output %q, want lines starting %q", out.String(), want)
	}
	for _, args := range [][]string{{"check", "--root"}, {"check", "--bogus"}, {"check", "--root", "testdata/no-such-folder"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			errOut.Reset()
			if code := testOptions.Main(t.Context(), args, &out, &errOut); code != 2 {
				t.Errorf("%v: exit %d, want 2", args, code)
			}
		})
	}
}

func TestTemplateList(t *testing.T) {
	files, err := filepath.Glob("../../templates/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("templates: %v %v", files, err)
	}
	var want []string
	for _, f := range files {
		// the rule-author templates are not docs templates and not embedded
		if b := filepath.Base(f); b != "claude-rules-example.md" && b != "rule-file-template.md" {
			want = append(want, b)
		}
	}
	slices.Sort(want)
	var out, errOut bytes.Buffer
	if code := testOptions.Main(t.Context(), []string{"template", "--list"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if got := strings.Fields(out.String()); !slices.Equal(got, want) {
		t.Errorf("list %v, want %v", got, want)
	}
}

func TestTemplateBytes(t *testing.T) {
	want, err := os.ReadFile("../../templates/adr-template.md")
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := testOptions.Main(t.Context(), []string{"template", "adr-template.md"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Error("adr-template.md bytes differ from core/templates/adr-template.md")
	}
}

func TestTemplateUnknown(t *testing.T) {
	for _, args := range [][]string{{"template", "nope.md"}, {"template"}, {"template", "../VERSION"}, {"template", "a.md", "b.md"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := testOptions.Main(t.Context(), args, &out, &errOut); code != 2 || out.Len() != 0 {
				t.Errorf("%v: exit %d, out %q", args, code, out.String())
			}
		})
	}
}

// A quoted status followed by text that is no comment is invalid, not the quoted value.
func TestCheckQuotedStatusWithTrailingText(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/0001-queue-for-jobs.md",
		"---\nstatus: \"accepted\" junk\ndate: 2026-02-01\n---\n\n# Queue for jobs\n")
	var hit bool
	for _, f := range check(t, root) {
		if f.Rule == "adr_front_matter" && f.Path == "docs/decisions/0001-queue-for-jobs.md" && f.Line == 2 &&
			strings.Contains(f.Message, `status "\"accepted\" junk" is not`) {
			hit = true
		}
	}
	if !hit {
		t.Errorf("no adr_front_matter finding for the trailing text: %+v", check(t, root))
	}
}

func TestRecordStatusDropsYAMLComment(t *testing.T) {
	// A record copied from adr-template.md keeps the comment after the value.
	got, madr := recordStatus([]byte("---\nstatus: accepted          # proposed | accepted\ndate: 2026-01-01\n---\n"))
	if got != "accepted" || !madr {
		t.Errorf("status %q madr %v", got, madr)
	}
}

func TestYAMLScalar(t *testing.T) {
	cases := []struct{ in, want string }{
		{`"a # b"`, `a # b`},
		{`"x" # c`, `x`},
		{`"a \"b\""`, `a "b"`},
		{`'it''s'`, `it's`},
		{`plain # c`, `plain`},
		{`"x"# c`, `x`},
		{`  plain  `, `plain`},
		{`'a # b' # c`, `a # b`},
		{`"a \\ b"`, `a \ b`},
		{`# only a comment`, ``},
		{`a#b`, `a#b`},
		{`"x"   # c`, `x`},
		// text after the closing quote that is no comment: YAML refuses the line, so the raw
		// value is kept and the status grammar flags it
		{`"accepted" junk`, `"accepted" junk`},
		{`'accepted'x`, `'accepted'x`},
	}
	for _, c := range cases {
		t.Run(c.in, func(t *testing.T) {
			if got := yamlScalar(c.in); got != c.want {
				t.Errorf("yamlScalar(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// The inventory (frontMatter, through recordStatus) and the check (frontMatterFields) read the
// same front matter: one reader, frontMatterLines.
func TestFrontMatterSameInScanAndCheck(t *testing.T) {
	cases := []struct {
		name, text string
		ok         bool
		want       map[string]string
	}{
		{"crlf", "---\r\nstatus: accepted\r\ndate: 2026-03-01\r\n---\r\n\r\n# A\r\n", true,
			map[string]string{"status": "accepted", "date": "2026-03-01"}},
		{"four dashes inside", "---\ncategory: data\n----\nstatus: accepted\ndate: 2026-03-01\n---\n# A\n", true,
			map[string]string{"category": "data", "status": "accepted", "date": "2026-03-01"}},
		{"dashes and text inside", "---\ncategory: data\n--- x\nstatus: accepted\n---\n# A\n", true,
			map[string]string{"category": "data", "status": "accepted"}},
		{"closer with trailing blanks", "---\nstatus: \"accepted\" # c\n--- \t\n# A\n", true,
			map[string]string{"status": "accepted"}},
		{"missing closer", "---\nstatus: accepted\ndate: 2026-03-01\n# A\n", false, nil},
		{"no opener", "# A\n---\nstatus: accepted\n---\n", false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inv, invOK := frontMatter([]byte(c.text))
			chk, _, chkOK := frontMatterFields(c.text)
			if invOK != c.ok || chkOK != c.ok {
				t.Errorf("%s: inventory ok %v, check ok %v, want %v", c.name, invOK, chkOK, c.ok)
				return
			}
			if !c.ok {
				return
			}
			got := map[string]string{}
			for k, e := range chk {
				got[k] = e.value
			}
			if fmt.Sprint(inv) != fmt.Sprint(got) || fmt.Sprint(got) != fmt.Sprint(c.want) {
				t.Errorf("%s: inventory %v, check %v, want %v", c.name, inv, got, c.want)
			}
		})
	}
}

// docs inventory and docs check agree on the project's copy of the record template: neither
// asks it for a status line.
func TestInventoryAndCheckAgreeOnTemplateCopy(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/adr-template.md", "# {short title}\n\n## Context and Problem Statement\n\n{text}\n")
	none(t, check(t, root))
	inv, err := Scan(t.Context(), root, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if c := capability(t, inv, "status_lines"); strings.Contains(c.Detail, "adr-template.md") {
		t.Errorf("status_lines %+v counts the template copy", c)
	}
}

// The files past the cap are one finding: the guard cannot vouch for them.
func TestCheckCapOverflowIsAFinding(t *testing.T) {
	c := &checker{p: &probe{overflow: 2, maxFiles: 7}}
	c.skipped()
	only(t, c.out, "status_line", "docs", 0)
	if !strings.Contains(c.out[0].Message, "2 more files beyond the cap of 7") {
		t.Errorf("message %q", c.out[0].Message)
	}
}

// End to end: Markdown files past the cap make docs check exit 1; files that are not Markdown
// past it do not.
func TestCheckCapOverflowExitCode(t *testing.T) {
	root := formatOK(t)
	mds := 0
	_ = filepath.WalkDir(filepath.Join(root, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
			mds++
		}
		return nil
	})
	o := testOptions
	o.checkMaxFiles = mds
	for i := 0; i < mds+2; i++ {
		put(t, root, fmt.Sprintf("docs/assets/img-%03d.png", i), "png")
	}
	var out, errOut bytes.Buffer
	if code := o.Main(t.Context(), []string{"check", "--root", root}, &out, &errOut); code != 0 {
		t.Fatalf("assets past the cap: exit %d, %s%s", code, out.String(), errOut.String())
	}
	o.checkMaxFiles = mds - 1
	out.Reset()
	if code := o.Main(t.Context(), []string{"check", "--root", root}, &out, &errOut); code != 1 || !strings.Contains(out.String(), "docs:0: status_line: 1 more file beyond the cap of") {
		t.Errorf("a doc past the cap: exit %d, %s", code, out.String())
	}
}

// withProductLog writes a product log with the first two ids and lists it in the docs index.
func withProductLog(t *testing.T, root string) {
	t.Helper()
	log := "> **Status (2026-04-01):** current — product decisions\n\n" +
		fmt.Sprintf("### D%d — Dark mode (2026-01-01, owner)\n\n- **D%d.** Short labels.\n", 1, 2)
	put(t, root, "docs/product/decisions.md", log)
	put(t, root, "docs/README.md", readFixture(t, "docs/README.md")+"\n[product/decisions.md](product/decisions.md)\n")
}

// D<n> counts only in a citation context: not in a file name, a code span, a fenced block, or
// glued to a letter or digit.
func TestProductCiteOnlyInCitationContext(t *testing.T) {
	d := func(n int) string { return fmt.Sprintf("D%d", n) }
	const head = "> **Status (2026-04-01):** current — the plan\n\n"
	for _, body := range []string{
		d(3) + ".js renders the chart.",
		"The id `" + d(12) + "` is an example.",
		"```\n" + d(12) + "\n```",
		"~~~text\nsee " + d(12) + ".\n~~~",
		"The I" + d(12) + " form.",
		"The " + d(12) + "x board.",
		"(" + d(12) + "a)",
		"see " + d(1) + ".",
	} {
		t.Run(body, func(t *testing.T) {
			root := formatOK(t)
			withProductLog(t, root)
			put(t, root, "docs/roadmap.md", head+body+"\n")
			if got := check(t, root); len(got) != 0 {
				t.Errorf("%q: got %+v, want no finding", body, got)
			}
		})
	}
	for _, c := range []struct {
		body string
		n    int
	}{
		{"see " + d(12) + ".", 1},
		{"(" + d(12) + ")", 1},
		{d(12) + ", " + d(13), 2},
		{"[" + d(12) + "]; and " + d(13) + ":", 2},
		{d(12), 1},
		{"see\t" + d(12) + "\tand " + d(13), 2},
	} {
		t.Run(c.body, func(t *testing.T) {
			root := formatOK(t)
			withProductLog(t, root)
			put(t, root, "docs/roadmap.md", head+c.body+"\n")
			got := check(t, root)
			if len(got) != c.n {
				t.Errorf("%q: got %+v, want %d findings", c.body, got, c.n)
				return
			}
			for _, f := range got {
				if f.Rule != "cited_id_missing" || f.Path != "docs/roadmap.md" || f.Line != 3 {
					t.Errorf("%q: finding %+v", c.body, f)
				}
			}
		})
	}
}

// The index row's status is read from its Status cell, not from any word of the row.
func TestIndexStatusMatchesStatusCell(t *testing.T) {
	root := formatOK(t)
	put(t, root, "docs/decisions/README.md", strings.Replace(readFixture(t, "docs/decisions/README.md"),
		"| Search later | architecture | proposed |", "| Search later, once accepted | architecture | accepted |", 1))
	only(t, check(t, root), "index_missing", "docs/decisions/0004-search-later.md", 2)
	// The title says accepted, the Status cell says proposed: the record is accepted.
	put(t, root, "docs/decisions/0004-search-later.md", record("accepted", "category: architecture\n"))
	put(t, root, "docs/decisions/README.md", strings.Replace(readFixture(t, "docs/decisions/README.md"),
		"| Search later |", "| Search later, accepted soon |", 1))
	only(t, check(t, root), "index_missing", "docs/decisions/0004-search-later.md", 2)
	// Status cell with markup, and columns in another order.
	put(t, root, "docs/decisions/README.md", "> **Status (2026-04-01):** current — the decision log index\n\n# Decisions\n\n"+
		"| Status | Number | Title | Category |\n|:--|--|--|--|\n"+
		"| **accepted** | [0001](0001-queue-for-jobs.md) | Queue for jobs | architecture |\n"+
		"| `accepted` | [0002](0002-one-database.md) | One database | data |\n"+
		"| accepted | [0004](0004-search-later.md) | Search later | architecture |\n\n"+
		"**Category legend**: `architecture`, `data`, `testing`.\n")
	none(t, check(t, root))
}

// The fallback row (an entry naming the record outside a table's first cell) is an index item, a
// table row or a list item: a prose line naming the record is not its row.
func TestRecordRowFallbackOnlyInIndexItems(t *testing.T) {
	idx := strings.Replace(readFixture(t, "docs/decisions/README.md"),
		"| [0004](0004-search-later.md) | Search later | architecture | proposed | 2026-02-04 |\n", "", 1)
	root := formatOK(t)
	put(t, root, "docs/decisions/README.md", idx+"\nSee [0004](0004-search-later.md), proposed for now.\n")
	only(t, check(t, root), "index_missing", "docs/decisions/0004-search-later.md", 1)
	for _, item := range []string{"- ", "* ", "1. ", "  12. "} {
		t.Run(fmt.Sprintf("%q", item), func(t *testing.T) {
			root := formatOK(t)
			put(t, root, "docs/decisions/README.md", idx+"\n"+item+"[0004](0004-search-later.md) Search later, proposed\n")
			if got := check(t, root); len(got) != 0 {
				t.Errorf("item %q: got %+v, want no finding", item, got)
			}
		})
	}
}

// ADR-NNNN in a code span or a fenced block is an example, not a citation.
func TestADRCiteSkipsCode(t *testing.T) {
	const head = "> **Status (2026-04-01):** current — the plan\n\n"
	for _, body := range []string{
		"The id `" + adr(7) + "` is an example.",
		"```\n" + adr(7) + "\n```",
		"~~~md\nsee " + adr(7) + ".\n~~~",
	} {
		t.Run(body, func(t *testing.T) {
			root := formatOK(t)
			put(t, root, "docs/roadmap.md", head+body+"\n")
			if got := check(t, root); len(got) != 0 {
				t.Errorf("%q: got %+v, want no finding", body, got)
			}
		})
	}
	root := formatOK(t)
	put(t, root, "docs/roadmap.md", head+"```\nx\n```\n\nSee `x` and "+adr(7)+".\n")
	only(t, check(t, root), "cited_id_missing", "docs/roadmap.md", 7)
}

// [spec] specs replaces the default spec globs: a file it matches is a spec, a file in
// docs/specs/ no longer is.
func TestCheckUsesSpecGlobs(t *testing.T) {
	root := formatOK(t)
	put(t, root, "buenzli.toml", "[spec]\nspecs = [\"docs/design/**/*.md\"]\n")
	put(t, root, "docs/design/x.md", "# A design\n")
	put(t, root, "docs/specs/x.md", "# A spec by the defaults\n")
	only(t, check(t, root), "status_line", "docs/specs/x.md", 1)
}

// docs inventory and docs check decide spec and plan files by the same [spec] globs (M5: the
// inventory decided by folder name): a spec by the project's glob is exempt in both, a file in
// docs/specs/ or a folder below docs/plans/ is not, and [spec] choice = "playbook" holds specs to
// the status line in both.
func TestInventoryAndCheckAgreeOnSpecGlobs(t *testing.T) {
	missing := func(t *testing.T, root string) (fromCheck, fromInventory []string) {
		t.Helper()
		for _, f := range check(t, root) {
			if f.Rule == "status_line" {
				fromCheck = append(fromCheck, f.Path)
			}
		}
		inv, err := Scan(t.Context(), root, 200, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if _, list, ok := strings.Cut(capability(t, inv, "status_lines").Detail, "without a status line: "); ok {
			fromInventory = strings.Split(list, ", ")
		}
		slices.Sort(fromCheck)
		slices.Sort(fromInventory)
		return fromCheck, fromInventory
	}
	root := formatOK(t)
	put(t, root, "buenzli.toml", "[spec]\nspecs = [\"docs/design/**/*.md\"]\n")
	put(t, root, "docs/design/x.md", "# A design\n")
	put(t, root, "docs/specs/x.md", "# A spec by the defaults\n")
	put(t, root, "docs/plans/sub/p.md", "# Not a plan by the default glob\n")
	want := []string{"docs/plans/sub/p.md", "docs/specs/x.md"}
	if c, i := missing(t, root); !slices.Equal(c, want) || !slices.Equal(i, want) {
		t.Errorf("check %v, inventory %v, want %v", c, i, want)
	}
	put(t, root, "buenzli.toml", "[spec]\nchoice = \"playbook\"\nspecs = [\"docs/design/**/*.md\"]\n")
	want = []string{"docs/design/x.md", "docs/plans/sub/p.md", "docs/specs/x.md"}
	if c, i := missing(t, root); !slices.Equal(c, want) || !slices.Equal(i, want) {
		t.Errorf("playbook: check %v, inventory %v, want %v", c, i, want)
	}
}

// The inventory's spec folders come from the [spec] specs globs (M5): a project's own glob makes
// its folder a spec folder, docs/specs/ is none without a match there, and a split spec below a
// spec folder still goes to the owner list.
func TestInventorySpecFoldersFollowTheGlobs(t *testing.T) {
	root := formatOK(t)
	put(t, root, "buenzli.toml", "[spec]\nspecs = [\"docs/design/*.md\"]\n")
	put(t, root, "docs/design/2026-01-02-a.md", "# A design\n")
	put(t, root, "docs/design/big/part.md", "# Part of a split spec\n")
	put(t, root, "docs/specs/old.md", "# Not a spec by the project's globs\n")
	inv, err := Scan(t.Context(), root, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(inv.SpecFolders, []string{"docs/design"}) {
		t.Errorf("spec folders %v, want [docs/design]", inv.SpecFolders)
	}
	if !slices.Contains(inv.OwnerList, "docs/design/big: a spec split into a folder; not migrated (a spec is one file)") {
		t.Errorf("owner list %v lacks the split spec", inv.OwnerList)
	}
	if c := capability(t, inv, "specs"); c.State != Equivalent || !strings.Contains(c.Detail, "docs/design: 1 specs, 1 dated") {
		t.Errorf("specs capability %+v", c)
	}
}

// Each docs entry carries its kind by the [spec] globs, the one predicate docs check uses (I1:
// the skills chose specs and plans by folder name): a spec or plan by the project's globs is
// "spec" / "plan" wherever it sits, a file in docs/specs/ the globs do not match is a "doc".
func TestInventoryDocKindFollowsTheGlobs(t *testing.T) {
	root := formatOK(t)
	put(t, root, "buenzli.toml", "[spec]\nspecs = [\"docs/design/*-spec.md\"]\nplans = [\"docs/work/*.md\"]\n")
	put(t, root, "docs/design/a-spec.md", "# A spec\n")
	put(t, root, "docs/design/architecture.md", "# Not a spec\n")
	put(t, root, "docs/work/p.md", "# A plan\n")
	put(t, root, "docs/specs/x.md", "# A doc by these globs\n")
	inv, err := Scan(t.Context(), root, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, e := range inv.Docs {
		kinds[e.Path] = e.Kind
		if e.Kind != "spec" && e.Kind != "plan" && e.Kind != "doc" {
			t.Errorf("%s: kind %q", e.Path, e.Kind)
		}
	}
	want := map[string]string{
		"docs/design/a-spec.md": "spec", "docs/design/architecture.md": "doc",
		"docs/work/p.md": "plan", "docs/specs/x.md": "doc",
	}
	for rel, k := range want {
		if kinds[rel] != k {
			t.Errorf("%s: kind %q, want %q", rel, kinds[rel], k)
		}
	}
	// the field is in the JSON the skills read
	var out, errOut bytes.Buffer
	if code := testOptions.Main(t.Context(), []string{"inventory", "--root", root, "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), `"path": "docs/design/a-spec.md"`) || !strings.Contains(out.String(), `"kind": "spec"`) {
		t.Errorf("JSON lacks the kind: %s", out.String())
	}
}

// A folder is a spec folder when a spec was found in it, not only when a spec.md there would
// match (M2): under a name-specific glob such as docs/design/*-spec.md a spec split into a
// subfolder still goes to the owner list.
func TestInventorySplitSpecUnderANameSpecificGlob(t *testing.T) {
	root := formatOK(t)
	put(t, root, "buenzli.toml", "[spec]\nspecs = [\"docs/design/*-spec.md\"]\n")
	put(t, root, "docs/design/2026-01-02-a-spec.md", "# A spec\n")
	put(t, root, "docs/design/big/part.md", "# Part of a split spec\n")
	inv, err := Scan(t.Context(), root, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(inv.OwnerList, "docs/design/big: a spec split into a folder; not migrated (a spec is one file)") {
		t.Errorf("owner list %v lacks the split spec", inv.OwnerList)
	}
	if !slices.Equal(inv.SpecFolders, []string{"docs/design"}) {
		t.Errorf("spec folders %v, want [docs/design]", inv.SpecFolders)
	}
}

// A decision log folder and a history folder next to the spec files are no split spec: the
// split-spec owner list holds the other folders only.
func TestInventorySplitSpecSkipsDecisionAndHistory(t *testing.T) {
	root := formatOK(t)
	put(t, root, "buenzli.toml", "[spec]\nspecs = [\"docs/*-spec.md\"]\n")
	put(t, root, "docs/a-spec.md", "# A spec\n")
	put(t, root, "docs/decisions/0001-x.md", "# X\n")
	put(t, root, "docs/history/old.md", "# Old\n")
	put(t, root, "docs/guides/how.md", "# How\n")
	inv, err := Scan(t.Context(), root, 200, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var split []string
	for _, o := range inv.OwnerList {
		if strings.Contains(o, "a spec split into a folder") {
			split = append(split, strings.SplitN(o, ":", 2)[0])
		}
	}
	if !slices.Contains(split, "docs/guides") || slices.Contains(split, "docs/decisions") || slices.Contains(split, "docs/history") {
		t.Errorf("split-spec owner list %v, want docs/guides and neither docs/decisions nor docs/history", split)
	}
}

// The count lines say "1 more file", never "1 more files".
func TestCountLinesSingular(t *testing.T) {
	cases := map[string]string{
		moreFiles(1): "1 more file", moreFiles(2): "2 more files", moreFiles(0): "0 more files",
		notMarkdown(1): "1 more file that is not Markdown", notMarkdown(3): "3 more files that are not Markdown",
	}
	for got, want := range cases {
		t.Run(want, func(t *testing.T) {
			if got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
	c := &checker{p: &probe{overflow: 1, maxFiles: 7}}
	c.skipped()
	if c.out[0].Message != "1 more file beyond the cap of 7; not checked" {
		t.Errorf("message %q", c.out[0].Message)
	}
}

// TestCheckerReBadPatternIsAnError: a pattern that does not compile is an error the check run
// returns, never a panic; the matcher it hands back matches nothing, and a good pattern after it
// still works.
func TestCheckerReBadPatternIsAnError(t *testing.T) {
	c := &checker{}
	if got := c.re(`(unclosed`).MatchString("(unclosed"); got {
		t.Errorf("re(%q).MatchString = true, want a matcher that matches nothing", `(unclosed`)
	}
	if c.err == nil {
		t.Fatalf("re(%q) left checker.err nil, want the compile error", `(unclosed`)
	}
	first := c.err
	if !c.re(`ok`).MatchString("ok") {
		t.Errorf("re(%q) after a bad pattern does not match %q", `ok`, "ok")
	}
	if c.err != first {
		t.Errorf("checker.err = %v after a later good pattern, want the first error %v", c.err, first)
	}
}

func TestAllStatusLinesFailHint(t *testing.T) {
	const hint = "hint: no document uses docs format 1 yet; run the docs-migrate skill, or choose \"own\" in the docs offer"
	run := func(t *testing.T, root string) (code int, lines []string, stderr string) {
		t.Helper()
		var out, errb bytes.Buffer
		code = checkMain(t.Context(), root, defaultCheckMaxFiles, &out, &errb)
		return code, strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n"), errb.String()
	}
	t.Run("every document fails", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "docs/a.md", "# A\n\nno status line\n")
		put(t, root, "docs/b.md", "# B\n\nno status line\n")
		code, lines, stderr := run(t, root)
		if code != 1 {
			t.Errorf("checkMain(every document fails) = %d, want 1; stderr %q", code, stderr)
		}
		if got := lines[len(lines)-1]; got != hint {
			t.Errorf("last line = %q, want %q", got, hint)
		}
		if n := strings.Count(strings.Join(lines, "\n"), "hint:"); n != 1 {
			t.Errorf("%d hint lines, want 1", n)
		}
	})
	t.Run("one document passes", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "docs/a.md", "# A\n\nno status line\n")
		put(t, root, "docs/b.md", "> **Status (2026-03-01):** current — written for the test.\n\n# B\n")
		code, lines, stderr := run(t, root)
		if code != 1 {
			t.Errorf("checkMain(one document passes) = %d, want 1; stderr %q", code, stderr)
		}
		for _, l := range lines {
			if strings.HasPrefix(l, "hint:") {
				t.Errorf("unexpected hint line %q", l)
			}
		}
	})
}
