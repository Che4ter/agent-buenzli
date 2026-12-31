package docs

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/templates"
	"github.com/google/go-cmp/cmp"
)

const currentDoc = "> **Status (2026-03-01):** current — written for the test.\n\n# A document\n"

// TestCheckAcceptsEveryLinkForm: every Markdown link form lists a document, in the docs index, the
// decision index and the inventory; a link in code is none, and a dead one is still found.
func TestCheckAcceptsEveryLinkForm(t *testing.T) {
	links := "[a](my%20doc.md) [b](<other doc.md>) [c](c.md 'title') [d](d.md (title))\n\n" +
		"```\n[example](nowhere.md)\n```\n\n`[example](nowhere-either.md)`\n"
	docNames := []string{"my doc.md", "other doc.md", "c.md", "d.md"}

	t.Run("docs index", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "docs/README.md", currentDoc+links)
		for _, n := range docNames {
			put(t, root, "docs/"+n, currentDoc)
		}
		none(t, check(t, root))
		put(t, root, "docs/README.md", currentDoc+links+"[e](<gone doc.md>)\n")
		only(t, check(t, root), "index_dead", "docs/README.md", 0)
	})

	t.Run("decision index", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "docs/README.md", currentDoc+"[decisions](decisions/README.md)\n")
		put(t, root, "docs/decisions/0001-a%20b.md", record("accepted"))
		index := func(status string) string {
			return currentDoc + "\nCategory legend: `data`.\n\n" +
				"```\n| [x](0001-a%2520b.md) | rejected |\n```\n\n" +
				"| Record | Status | Note |\n|---|---|---|\n" +
				// Cites the record before its own row does: the first cell decides.
				"| other | see [it](0001-a%2520b.md) | |\n" +
				"| [one \\| two](<0001-a%2520b.md> 'title') | " + status + "\n"
		}
		put(t, root, "docs/decisions/README.md", index("accepted \\|"))
		none(t, check(t, root))
		put(t, root, "docs/decisions/README.md", index("rejected | once accepted |"))
		only(t, check(t, root), "index_missing", "docs/decisions/0001-a%20b.md", 0)
	})

	t.Run("inventory", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "docs/README.md", currentDoc+links)
		for _, n := range docNames {
			put(t, root, "docs/"+n, currentDoc)
		}
		inv := scan(t, root)
		if c := capability(t, inv, "docs_index"); !strings.Contains(c.Detail, "links 4 of 4") {
			t.Errorf("docs_index = %q, want 4 of 4 linked", c.Detail)
		}
	})
}

// TestResolveLink: a URL, an absolute path and an anchor of the file itself point at no file.
func TestResolveLink(t *testing.T) {
	for target, want := range map[string]string{
		"":                      "",
		"https://example.org/a": "",
		"mailto:someone":        "",
		"tel:117":               "",
		"?tab=readme":           "",
		"/abs.md":               "",
		"a.md?plain=1":          "docs/a.md",
		"a.md":                  "docs/a.md",
		"../README.md":          "README.md",
	} {
		t.Run(target, func(t *testing.T) {
			got, ok := resolveLink("docs/README.md", target)
			if got != want || ok != (want != "") {
				t.Errorf("resolveLink(%q) = %q, %v, want %q", target, got, ok, want)
			}
		})
	}
}

// TestSkeletonFromTemplatesIsClean writes the docs skeleton as the notes of the templates say: the
// note line goes, and so does every row and line marked "(add when created)".
func TestSkeletonFromTemplatesIsClean(t *testing.T) {
	root := t.TempDir()
	skeleton := map[string]string{
		"docs/README.md":                 "docs-README.md",
		"docs/decisions/README.md":       "decisions-README.md",
		"docs/decisions/adr-template.md": "adr-template.md",
		"docs/product/decisions.md":      "product-decisions.md",
		"docs/product/ideas.md":          "ideas.md",
		"docs/architecture/README.md":    "arc42-README.md",
	}
	for rel, name := range skeleton {
		data, err := fs.ReadFile(templates.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		_, body, _ := strings.Cut(string(data), "\n\n")
		var kept []string
		for _, l := range strings.Split(body, "\n") {
			if !strings.Contains(l, "(add when created)") {
				kept = append(kept, strings.ReplaceAll(l, "YYYY-MM-DD):**", "2026-03-01):**"))
			}
		}
		put(t, root, rel, strings.Join(kept, "\n"))
	}
	none(t, check(t, root))

	// Every file of the skeleton is listed in the index template.
	index, err := fs.ReadFile(templates.FS, "docs-README.md")
	if err != nil {
		t.Fatal(err)
	}
	listed := linkTargets("docs/README.md", index)
	for rel := range skeleton {
		if rel != "docs/README.md" && !listed[rel] {
			t.Errorf("docs-README.md does not list %s", rel)
		}
	}
}

// TestLinksOutsideComments: what stands in an HTML comment is no link, and the line numbers stay.
func TestLinksOutsideComments(t *testing.T) {
	const text = "a <!-- [x](gone.md)\n[y](gone.md) --> [b](b.md)\n\n<!-- [z](gone.md) -->\n[c](c.md)\n"
	_, got := linkLines("docs/README.md", []byte(text))
	if diff := cmp.Diff(map[string]int{"docs/b.md": 2, "docs/c.md": 5}, got); diff != "" {
		t.Errorf("linkLines(%q) (-want +got):\n%s", text, diff)
	}
}
