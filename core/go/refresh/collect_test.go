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
		want ciVersion
	}{
		{setupUse + " # v0.7.0", ciOther},
		{setupUse + " # v0.8.0", ciSame},
		{setupUse, ciUnread},
		{"      - uses: Che4ter/agent-buenzli/setup@v0.8.0", ciSame},
		{"      - uses: \"Che4ter/agent-buenzli/setup@v0.8.0\"", ciSame},
		{"      - uses: Che4ter/agent-buenzli/setup@v0.7.0", ciOther},
		{"      - uses: Che4ter/agent-buenzli/setup@v0.7.0 # v0.8.0", ciOther},
		{"      - uses: Che4ter/agent-buenzli/setup@v0.8.0 # pinned", ciSame},
		{"# " + setupUse + " # v0.7.0", ciNone},
		{"  run: sh setup/install.sh --version 0.7.0 --dir .tools/buenzli", ciOther},
		{"  run: sh setup/install.sh --version=v0.7.0", ciOther},
		{"  run: sh setup/install.sh --version \"0.8.0\" --dir .tools/buenzli", ciSame},
		{"  run: ./install.ps1 -Version 0.7.0 -Dir buenzli", ciOther},
		{"  run: sh install.sh --version 1.2.3 --dir other", ciNone},
		{"  run: sh setup/install.sh --version $VERSION", ciUnread},
		{"  run: echo done # sh setup/install.sh --version 0.7.0", ciNone},
		{"  run: mix test", ciNone},
		{"  BUENZLI_VERSION: v0.7.0", ciOther},
		{"  BUENZLI_VERSION: \"0.8.0\"", ciSame},
		{"  run: export BUENZLI_BIN_VERSION=0.7.0", ciOther},
		{"  buenzli-version: 0.7.0", ciOther},
		{"  run: curl -fL https://github.com/Che4ter/agent-buenzli/releases/download/v0.7.0/buenzli-linux-amd64", ciOther},
		{"  run: curl -fL https://github.com/Che4ter/agent-buenzli/releases/download/v0.8.0/buenzli-linux-amd64", ciSame},
		{"  run: curl -fL https://github.com/Che4ter/agent-buenzli/releases/download/$V/buenzli-linux-amd64", ciUnread},
		{"  run: gh release download v0.7.0 -R Che4ter/agent-buenzli", ciOther},
		{"  run: gh release download -R Che4ter/agent-buenzli", ciUnread},
		{"  run: curl -fL https://github.com/Che4ter/agent-buenzli/releases/latest/download/buenzli-linux-amd64", ciUnread},
		{"  run: go install github.com/Che4ter/agent-buenzli/core/go/cmd/buenzli@main", ciUnread},
		{"  repository: Che4ter/agent-buenzli", ciUnread},
		{"  run: mix buenzli.rules_sync # 0.7.0", ciNone},
		{"  key: buenzli-${{ hashFiles('mix.lock') }}-1.2.3", ciNone},
		{"  path: ~/.cache/agent-buenzli", ciNone},
		{"  run: ./setup/install.sh", ciNone},
		// a way of its own to say the version
		{"  env: { BUENZLI_VERSION: 0.7.0 }", ciOther},
		{"  buenzli-version: [0.7.0, 0.8.0]", ciOther},
		{"  buenzli-version: [0.8.0]", ciSame},
		{"  buenzli-version:", ciUnread},
		{"  run: BUENZLI_VERSION=0.7.0 ./ci/install.sh", ciOther},
		{"  run: export BUENZLI_VERSION=0.8.0 && ./ci/x.sh", ciSame},
		{"  run: echo \"BUENZLI_VERSION=0.7.0\" >> $GITHUB_ENV", ciOther},
		{"  AGENT_BUENZLI_VERSION: 0.7.0", ciOther},
		{"  BUENZLI_TAG: v0.7.0", ciOther},
		{"  run: ./ci/install-buenzli.sh 0.7.0", ciOther},
		{"  run: ./ci/install-buenzli.sh", ciUnread},
		{"  run: docker run ghcr.io/me/buenzli:0.7.0 fetch-rules --check", ciOther},
		{"  run: docker run ghcr.io/me/buenzli fetch-rules --check", ciUnread},
		{"  uses: ./.github/actions/setup-buenzli", ciUnread},
		// the wanted version, as the names of files have it
		{"  run: curl -fL https://github.com/Che4ter/agent-buenzli/archive/refs/tags/v0.8.0.tar.gz", ciSame},
		{"  run: curl -fL https://github.com/Che4ter/agent-buenzli/releases/download/v0.8.0/agent-buenzli-0.8.0.zip", ciSame},
		{"  run: curl -fL https://github.com/Che4ter/agent-buenzli/archive/refs/tags/v0.8.0-rc.1.tar.gz", ciOther},
		{"  run: curl -fLo buenzli https://example.org/buenzli_0.7.0_linux_amd64", ciOther},
		{"  run: curl -fLo buenzli https://example.org/buenzli-0.8.0-linux-amd64", ciSame},
		{"  run: go install example.org/tool@v1.2.3 && go install github.com/Che4ter/agent-buenzli/core/go/cmd/buenzli@v0.8.0", ciSame},
		// it installs nothing
		{"  path: vendor/agent-buenzli", ciNone},
		{"  if: github.repository != 'Che4ter/agent-buenzli'", ciNone},
		{"  - name: Rules of Che4ter/agent-buenzli 0.7.0", ciNone},
		{"  run: '\"$RUNNER_TEMP/buenzli\" fetch-rules --check --root .'", ciNone},
		{"  run: echo \"${BUENZLI_SHA256}  $RUNNER_TEMP/buenzli\" | sha256sum --check -", ciNone},
		{"  run: chmod +x \"$RUNNER_TEMP/buenzli\"", ciNone},
		{"  run: buenzli docs check --root . && npx tool@1.2.3", ciNone},
	} {
		if got := readCILine(strings.TrimSpace(tc.line), "0.8.0"); got != tc.want {
			t.Errorf("readCILine(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestCILinesOfTheWorkflows(t *testing.T) {
	top := t.TempDir()
	long := "run: sh setup/install.sh --version 0.7.0 " + strings.Repeat("é", 300)
	writeFile(t, filepath.Join(top, ".github", "workflows", "a.yml"),
		"  run: sh setup/install.sh \\\n    --version 0.7.0\n# run: setup/install.sh --version 0.6.0\n"+long+"\n")
	lines, notes, unread := ciLines(top, "v0.8.0")
	want := []string{".github/workflows/a.yml: run: sh setup/install.sh      --version 0.7.0",
		".github/workflows/a.yml: " + string([]rune(long)[:maxCIRunes]) + " ..."}
	if diff := cmp.Diff(want, lines); diff != "" || notes != nil || unread {
		t.Errorf("ciLines notes %q, lines (-want +got):\n%s", notes, diff)
	}

	// a name that does not print on one line is quoted, and a folder that cannot be listed is told
	if runtime.GOOS != "windows" { // no such file name there
		odd := t.TempDir()
		writeFile(t, filepath.Join(odd, ".github", "workflows", "a\tb.yml"), "setup/install.sh --version 0.7.0 \x1b[1m\n")
		got, _, _ := ciLines(odd, "v0.8.0")
		if diff := cmp.Diff([]string{`".github/workflows/a\tb.yml": "setup/install.sh --version 0.7.0 \x1b[1m"`}, got); diff != "" {
			t.Errorf("ciLines of an odd name (-want +got):\n%s", diff)
		}
	}
	file := t.TempDir()
	writeFile(t, filepath.Join(file, ".github", "workflows"), "")
	if _, told, unread := ciLines(file, "v0.8.0"); len(told) != 1 || !unread {
		t.Errorf("notes of a workflows file = %q, want one", told)
	}

	// too many lines and a file that is too big are told
	for i := range maxCILines + 3 {
		writeFile(t, filepath.Join(top, ".github", "workflows", "b"+strconv.Itoa(i)+".yaml"), "setup/install.sh --version 0.7.0\n")
	}
	writeFile(t, filepath.Join(top, ".github", "workflows", "c.yml"), strings.Repeat("x", 1<<21))
	lines, notes, _ = ciLines(top, "v0.8.0")
	wantNotes := []string{"5 more CI lines install another version, or do not say which", "Not every workflow in .github/workflows could be read: check the versions CI installs"}
	if len(lines) != maxCILines {
		t.Errorf("ciLines = %d lines, want %d", len(lines), maxCILines)
	}
	if diff := cmp.Diff(wantNotes, notes); diff != "" {
		t.Errorf("notes (-want +got):\n%s", diff)
	}
}

// A version set by name in the same file is read there: that line is the one to edit.
func TestCILinesWithAVersionByName(t *testing.T) {
	const use = "      run: curl -fL https://github.com/Che4ter/agent-buenzli/releases/download/v${VERSION}/buenzli-linux-amd64\n"
	for name, tc := range map[string]struct {
		text string
		want []string
	}{
		"another version": {"env:\n  VERSION: 0.7.0\n" + use, []string{"VERSION: 0.7.0"}},
		"used twice":      {"env:\n  VERSION: 0.7.0\n" + use + use, []string{"VERSION: 0.7.0"}},
		"the wanted one":  {"env:\n  VERSION: \"0.8.0\" # buenzli\n" + use, nil},
		"set nowhere":     {"env:\n  VERSIONS: 0.8.0\n" + use, []string{strings.TrimSpace(use)}},
		"an expression":   {"env:\n  VERSION: 0.7.0\n" + strings.Replace(use, "${VERSION}", "${{ env.VERSION }}", 1), []string{"VERSION: 0.7.0"}},
		"of another tool on the line": {"env:\n  GO_VERSION: 1.27.5\nrun: docker run golang:$GO_VERSION go install github.com/Che4ter/agent-buenzli/core/go/cmd/buenzli@main\n",
			[]string{"run: docker run golang:$GO_VERSION go install github.com/Che4ter/agent-buenzli/core/go/cmd/buenzli@main"}},
		"beside the repository":  {"env:\n  VERSION: 0.8.0\nrun: gh release download \"v$VERSION\" -R Che4ter/agent-buenzli\n", nil},
		"for the install script": {"env:\n  VERSION: 0.7.0\nrun: sh setup/install.sh --version \"$VERSION\" --dir bin\n", []string{"VERSION: 0.7.0"}},
		"an input of an action":  {"env:\n  BUENZLI_VERSION: 0.8.0\nbuenzli-version: ${{ env.BUENZLI_VERSION }}\n", nil},
		"of something else":      {"env:\n  VERSION: 0.7.0\nrun: mix test\n", nil},
		"named after buenzli":    {"env:\n  BUENZLI_VERSION: v0.7.0\n" + strings.Replace(use, "v${VERSION}", "$BUENZLI_VERSION", 1), []string{"BUENZLI_VERSION: v0.7.0"}},
	} {
		t.Run(name, func(t *testing.T) {
			top := t.TempDir()
			writeFile(t, filepath.Join(top, ".github", "workflows", "ci.yml"), tc.text)
			var want []string
			for _, l := range tc.want {
				want = append(want, ".github/workflows/ci.yml: "+l)
			}
			got, notes, unread := ciLines(top, "v0.8.0")
			if diff := cmp.Diff(want, got); diff != "" || notes != nil || unread {
				t.Errorf("ciLines notes %q, unread %v, lines (-want +got):\n%s", notes, unread, diff)
			}
		})
	}
}
