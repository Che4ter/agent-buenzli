package templates

import (
	"io/fs"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestEmbeddedAreDocsTemplates pins the embedded set to the docs templates `buenzli docs template
// --list` serves (it lists this FS); the two rule-author templates stay out.
func TestEmbeddedAreDocsTemplates(t *testing.T) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	sort.Strings(got)
	want := []string{"adr-template.md", "arc42-README.md", "decisions-README.md", "docs-README.md",
		"ideas.md", "mechanism-register.md", "product-decisions.md", "reference-spec.md"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("embedded %v, want %v", got, want)
	}
}

// notEmbedded are the files of this folder that are no docs template (embed.go names them).
var notEmbedded = map[string]bool{
	"claude-rules-example.md": true, "rule-file-template.md": true, "CLAUDE.md.template": true,
}

// TestEveryDocsTemplateEmbedded fails when a docs template sits in this folder without its
// //go:embed line: the embedded set equals the folder's files minus the Go sources and the
// documented exclusions.
func TestEveryDocsTemplateEmbedded(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var folder []string
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".go") || notEmbedded[e.Name()] {
			continue
		}
		folder = append(folder, e.Name())
	}
	embedded, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range embedded {
		got = append(got, e.Name())
	}
	sort.Strings(folder)
	sort.Strings(got)
	if !reflect.DeepEqual(got, folder) {
		t.Errorf("embedded %v, but the folder's docs templates are %v: add the //go:embed line, or name the file in notEmbedded and embed.go", got, folder)
	}
}
