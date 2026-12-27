package refresh

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func report(r Result) string {
	var b strings.Builder
	writeReport(&b, r)
	return b.String()
}

func TestReport(t *testing.T) {
	got := report(Result{
		Branch: "buenzli/refresh-v0.8.0", Base: "0123456789abcdef0123456789abcdef01234567", BaseBranch: "main", Old: "v0.7.0", New: "v0.8.0", ByRef: true,
		DirtyConfig: "app/buenzli.toml",
		Files:       []string{".claude/rules/android-a.md", "new\nline", "buenzli.toml"},
		Rules:       RuleChanges{New: []string{"KT-03", "KT-04"}, Changed: []string{"KT-01"}, Gone: []string{"KT-02"}},
		Dirty:       []string{"buenzli.toml", "tab\there", "bad\xff"},
		Notes:       []string{"A note.", "git failed: fatal: a\nb"},
		CI:          []string{".github/workflows/ci.yml: install.sh --version 0.7.0"},
		Changelog:   []byte("# Changelog\n\n## v0.8.0\n\n### Upgrading from 0.7.0\n\nDo this.\n\n### core\n\n- x\n"),
	})
	want := `Refreshed the agent-buenzli rules from v0.7.0 to v0.8.0.
Branch: buenzli/refresh-v0.8.0
Base: 0123456789abcdef0123456789abcdef01234567 (main)
The new branch starts from main and holds its commits: merge it into main, or into another branch once main is merged there.

Changed files:
  .claude/rules/android-a.md
  "new\nline"
  buenzli.toml

Rules:
  new: KT-03, KT-04
  changed: KT-01
  gone: KT-02

Notes:
- A note.
- "git failed: fatal: a\nb"
- Uncommitted changes here are not in the branch and can conflict at the merge: buenzli.toml, "tab\there", "bad\xff"
- The rules on the branch were written without your uncommitted changes to app/buenzli.toml.
- The project's Git hooks did not run for the commit.

CI lines that install another version, or do not say which (not edited; correct them before you merge, with any checksum beside them):
  .github/workflows/ci.yml: install.sh --version 0.7.0

Upgrading, from the playbook's CHANGELOG.md:

## v0.8.0
### Upgrading from 0.7.0

Do this.

With auto = true under [refresh] in buenzli.toml a later refresh needs no question first; the merge stays yours.
Set it only once every place that runs ` + "`buenzli`" + ` for this project, CI included, has 0.8.0 or later.

Next: read the diff with ` + "`git diff HEAD...buenzli/refresh-v0.8.0`" + `, run the project's checks on that branch, then merge it.
`
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("report (-want +got):\n%s", diff)
	}
}

func TestReportWithNothingToShow(t *testing.T) {
	got := report(Result{Branch: "b", Base: "c", Old: "v0.7.0", New: "v0.8.0", Files: []string{"f"}, Auto: true})
	want := "Refreshed the agent-buenzli rules from v0.7.0 to v0.8.0.\nBranch: b\nBase: c (detached)\n\nChanged files:\n  f\n\nNotes:\n" +
		"- The project's Git hooks did not run for the commit.\n\nNext: read the diff with `git diff HEAD...b`, run the project's checks on that branch, then merge it.\n"
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("report (-want +got):\n%s", diff)
	}
	only := report(Result{Branch: "b", Old: "v0.7.0", New: "v0.8.0", Rules: RuleChanges{New: []string{"KT-03"}}})
	if !strings.Contains(only, "\nRules:\n  new: KT-03\n\nNotes:\n") {
		t.Errorf("report with new ids only = %q, want one line of ids", only)
	}
	// no section is picked without both versions
	log := []byte("## v0.8.0\n### Upgrading from 0.7.0\ntext\n")
	if got := report(Result{Branch: "b", Old: "main", New: "v0.8.0", Changelog: log}); strings.Contains(got, "Upgrading") {
		t.Errorf("report without an old version = %q, want no section", got)
	}
	if got, want := report(Result{Old: "v0.8.0", New: "v0.8.0"}), "Nothing to do: the pin is at v0.8.0 already.\n"; got != want {
		t.Errorf("report without a branch = %q, want %q", got, want)
	}
}

// A project that pins by `ref` installs the binary itself, so it hears what was read for CI.
func TestReportWithoutCILines(t *testing.T) {
	const want = "\nCI: no line found that installs another version; only .github/workflows was read.\n"
	for _, byRef := range []bool{true, false} {
		if got := report(Result{Branch: "b", Old: "v0.7.0", New: "v0.8.0", ByRef: byRef}); strings.Contains(got, want) != byRef {
			t.Errorf("report, ByRef %v = %q, want the line %q: %v", byRef, got, want, byRef)
		}
	}
	if got := report(Result{Branch: "b", Old: "v0.7.0", New: "v0.8.0", ByRef: true, CIUnread: true}); strings.Contains(got, "no line found") {
		t.Errorf("report with a workflow that was not read = %q, want no all-clear", got)
	}
}

func TestAutoHintOnlyFromV080(t *testing.T) {
	for _, tc := range []struct {
		new  string
		auto bool
		want bool
	}{{"v0.7.9", false, false}, {"v0.8.0", false, true}, {"v1.0.0", false, true}, {"v0.8.0", true, false}} {
		got := report(Result{Branch: "b", Old: "v0.6.0", New: tc.new, Auto: tc.auto})
		if has := strings.Contains(got, "[refresh]"); has != tc.want {
			t.Errorf("report for %s, auto %v: hint = %v, want %v", tc.new, tc.auto, has, tc.want)
		}
	}
}

func TestCommitMessage(t *testing.T) {
	for _, tc := range []struct {
		notes []Note
		want  string
	}{
		{nil, "Refresh the agent-buenzli rules from v0.7.0 to v0.8.0"},
		{[]Note{{Text: "one"}, {Text: "two\nlines"}, {Text: "three", Err: errors.New("no such folder")}},
			"Refresh the agent-buenzli rules from v0.7.0 to v0.8.0\n\n- one\n- \"two\\nlines\"\n- three"},
	} {
		if got := commitMessage("v0.7.0", "v0.8.0", tc.notes); got != tc.want {
			t.Errorf("commitMessage(%q) = %q, want %q", tc.notes, got, tc.want)
		}
	}
}
