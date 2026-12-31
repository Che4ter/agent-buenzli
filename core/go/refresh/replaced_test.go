package refresh

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/ownrules"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
)

func TestReplacedRules(t *testing.T) {
	before := map[string]string{"KT-01": "one\n", "KT-02": "two\n", "KT-03": "three\n", "KT-04": "four\n", "KT-05": "Retired: old.\n"}
	after := map[string]string{"KT-01": "other\n", "KT-02": "two\n", "KT-03": "Retired: no use; see KT-01.\n", "KT-05": "Retired: old.\n", "KT-06": "new\n"}
	own := []ownrules.Rule{
		{ID: "OWN-01", File: "a.md", Replaces: []string{"KT-04", "KT-02", "KT-01"}},
		{ID: "OWN-02", File: "a.md", Replaces: []string{"KT-03", "KT-05", "KT-06"}},
		{ID: "OWN-03", File: "b.md", Replaces: []string{"KT-01", "KT-09", "KT-01"}},
		{ID: "OWN-04", File: "b.md"},
	}
	want := []Replaced{
		{ID: "KT-01", Now: "changed", By: []string{"OWN-01 in a.md", "OWN-03 in b.md"}},
		{ID: "KT-03", Now: "retired", By: []string{"OWN-02 in a.md"}},
		{ID: "KT-04", Now: "gone", By: []string{"OWN-01 in a.md"}},
		{ID: "KT-09", Now: "unknown: in no rule file here, before or after", By: []string{"OWN-03 in b.md"}},
	}
	if diff := cmp.Diff(want, replacedRules(own, before, after)); diff != "" {
		t.Errorf("replacedRules (-want +got):\n%s", diff)
	}
	if got := replacedRules(nil, before, after); got != nil {
		t.Errorf("replacedRules without own rules = %v, want none", got)
	}
}

// The report names the project's own rules that replace a rule of the playbook which the refresh
// changes, retires or removes.
func TestReportNamesOwnRulesThatReplace(t *testing.T) {
	p := newProject(t, ".")
	rules := filepath.Join(p.playbook, "stacks", "android", "rules")
	tag := func(name string, files map[string]string) {
		t.Helper()
		for file, text := range files {
			writeFile(t, filepath.Join(rules, file), text)
		}
		refreshtest.Git(t, p.playbook, "add", "-A")
		refreshtest.Git(t, p.playbook, "commit", "-q", "-m", name)
		refreshtest.Git(t, p.playbook, "tag", "-f", name)
	}
	tag("v0.7.0", map[string]string{"a.md": "# A\n\n- **KT-01** one\n- **KT-02** two\n- **KT-03** three\n- **KT-04** four\n"})
	tag("v0.8.0", map[string]string{"a.md": "# A\n\n- **KT-01** other\n- **KT-02** two\n- **KT-03** Retired: no use.\n"})
	p.setConfig(t, config(p.playbook, "v0.7.0"))
	t.Setenv("XDG_CACHE_HOME", t.TempDir()) // the tags moved
	if _, err := (fetchrules.Options{}).Write(t.Context(), fetchrules.WriteRequest{Root: p.root, RepoBase: p.root}, io.Discard); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(p.root, rulesFolder, "own.md"), "# Own\n\n- **OWN-01** a *(replaces KT-01, KT-04)*\n- **OWN-02** b *(replaces KT-02)*\n"+
		"- **OWN-03** c *(replaces KT-03)*\n- **OWN-04** d *(replaces KT-99)*\n")
	p.commit(t, projconfig.Name, ".claude")
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	want := `
Rules:
  changed: KT-01, KT-03
  gone: KT-04

Own rules that replace a rule of the playbook (look whether the reason for each still holds):
  KT-01 (changed): OWN-01 in .claude/rules/own.md
  KT-03 (retired): OWN-03 in .claude/rules/own.md
  KT-04 (gone): OWN-01 in .claude/rules/own.md
  KT-99 (unknown: in no rule file here, before or after): OWN-04 in .claude/rules/own.md

Notes:
`
	if strings.Contains(stdout, "Changed by hand") {
		t.Errorf("Main names files as changed by hand that only lack the notes of the own rules: %s", stdout)
	}
	if code != 0 || !strings.Contains(stdout, want) {
		t.Errorf("Main = %d, %q, stdout = %s\nwant it to hold %s", code, stderr, stdout, want)
	}
}

// Own rules that cannot be read are a note, and the ids of the rules stay.
func TestOwnRulesThatCannotBeReadAreANote(t *testing.T) {
	p := newProject(t, ".")
	writeFile(t, filepath.Join(p.root, rulesFolder, "sub", "own.md"), strings.Repeat("x", 1<<21))
	p.commit(t, ".claude")
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	if code != 0 || !strings.Contains(stdout, "- Which own rules replace a rule of the playbook is not known: ") {
		t.Errorf("Main = %d, %q, %q, want the branch and the note", code, stdout, stderr)
	}
}
