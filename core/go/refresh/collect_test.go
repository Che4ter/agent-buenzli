package refresh

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestRuleIDsNewChangedGone(t *testing.T) {
	before, after := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(before, rulesFolder, "a.md"), "- **KT-01** one\n- **KT-02** two\n- **KT-03** three\n  body\n- **KT-05** moved\n")
	writeFile(t, filepath.Join(before, rulesFolder, "notes.txt"), "- **KT-09** not a rule file\n")
	writeFile(t, filepath.Join(after, rulesFolder, "a.md"), "- **KT-01** one\n- **KT-03** three\n  other body\n- **KT-04** four\n")
	writeFile(t, filepath.Join(after, rulesFolder, "b.md"), "- **KT-05** moved\n")
	read := func(root string) map[string]string {
		t.Helper()
		items, err := ruleItems(root)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	want := RuleChanges{New: []string{"KT-04"}, Changed: []string{"KT-03"}, Gone: []string{"KT-02"}}
	if diff := cmp.Diff(want, compareRules(read(before), read(after))); diff != "" {
		t.Errorf("compareRules (-want +got):\n%s", diff)
	}
	if got := read(t.TempDir()); len(got) != 0 {
		t.Errorf("ruleItems without a rules folder = %v, want none", got)
	}
	big := t.TempDir()
	writeFile(t, filepath.Join(big, rulesFolder, "big.md"), strings.Repeat("x", 1<<23))
	if _, err := ruleItems(big); err == nil {
		t.Error("ruleItems of a file above the cap: no error")
	}
}

func TestCILines(t *testing.T) {
	const setupUse = "      - uses: Che4ter/agent-buenzli/setup@0123456789012345678901234567890123456789"
	for _, tc := range []struct {
		line string
		want bool
	}{
		{setupUse + " # v0.7.0", true},
		{setupUse + " # v0.8.0", false},
		{setupUse, true},
		{"      - uses: Che4ter/agent-buenzli/setup@v0.8.0", false},
		{"      - uses: \"Che4ter/agent-buenzli/setup@v0.8.0\"", false},
		{"      - uses: Che4ter/agent-buenzli/setup@v0.7.0", true},
		{"      - uses: Che4ter/agent-buenzli/setup@v0.7.0 # v0.8.0", true},
		{"      - uses: Che4ter/agent-buenzli/setup@v0.8.0 # pinned", false},
		{"# " + setupUse + " # v0.7.0", false},
		{"  run: sh setup/install.sh --version 0.7.0 --dir .tools/buenzli", true},
		{"  run: sh setup/install.sh --version=v0.7.0", true},
		{"  run: sh setup/install.sh --version \"0.8.0\" --dir .tools/buenzli", false},
		{"  run: ./install.ps1 -Version 0.7.0 -Dir buenzli", true},
		{"  run: sh install.sh --version 1.2.3 --dir other", false},
		{"  run: sh setup/install.sh --version $VERSION", false},
		{"  run: echo done # sh setup/install.sh --version 0.7.0", false},
		{"  run: mix test", false},
	} {
		if got := installsOther(strings.TrimSpace(tc.line), "0.8.0"); got != tc.want {
			t.Errorf("installsOther(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestCILinesOfTheWorkflows(t *testing.T) {
	top := t.TempDir()
	long := "run: sh setup/install.sh --version 0.7.0 " + strings.Repeat("é", 300)
	writeFile(t, filepath.Join(top, ".github", "workflows", "a.yml"),
		"  run: sh setup/install.sh \\\n    --version 0.7.0\n# run: setup/install.sh --version 0.6.0\n"+long+"\n")
	lines, notes := ciLines(top, "v0.8.0")
	want := []string{".github/workflows/a.yml: run: sh setup/install.sh      --version 0.7.0",
		".github/workflows/a.yml: " + string([]rune(long)[:maxCIRunes]) + " ..."}
	if diff := cmp.Diff(want, lines); diff != "" || notes != nil {
		t.Errorf("ciLines notes %q, lines (-want +got):\n%s", notes, diff)
	}

	// a name that does not print on one line is quoted, and a folder that cannot be listed is told
	if runtime.GOOS != "windows" { // no such file name there
		odd := t.TempDir()
		writeFile(t, filepath.Join(odd, ".github", "workflows", "a\tb.yml"), "setup/install.sh --version 0.7.0 \x1b[1m\n")
		got, _ := ciLines(odd, "v0.8.0")
		if diff := cmp.Diff([]string{`".github/workflows/a\tb.yml": "setup/install.sh --version 0.7.0 \x1b[1m"`}, got); diff != "" {
			t.Errorf("ciLines of an odd name (-want +got):\n%s", diff)
		}
	}
	file := t.TempDir()
	writeFile(t, filepath.Join(file, ".github", "workflows"), "")
	if _, told := ciLines(file, "v0.8.0"); len(told) != 1 {
		t.Errorf("notes of a workflows file = %q, want one", told)
	}

	// too many lines and a file that is too big are told
	for i := range maxCILines + 3 {
		writeFile(t, filepath.Join(top, ".github", "workflows", "b"+strconv.Itoa(i)+".yaml"), "setup/install.sh --version 0.7.0\n")
	}
	writeFile(t, filepath.Join(top, ".github", "workflows", "c.yml"), strings.Repeat("x", 1<<21))
	lines, notes = ciLines(top, "v0.8.0")
	wantNotes := []string{"5 more CI lines install another version", "Not every workflow in .github/workflows could be read: check the versions CI installs"}
	if len(lines) != maxCILines {
		t.Errorf("ciLines = %d lines, want %d", len(lines), maxCILines)
	}
	if diff := cmp.Diff(wantNotes, notes); diff != "" {
		t.Errorf("notes (-want +got):\n%s", diff)
	}
}
