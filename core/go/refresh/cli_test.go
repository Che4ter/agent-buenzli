package refresh

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
)

// command is `buenzli refresh <args>` with o.
func command(t *testing.T, o Options, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb strings.Builder
	code = o.Main(t.Context(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestExitCodes(t *testing.T) {
	p := newProject(t, ".")
	o := p.options()
	panics := p.options()
	panics.After = func(Step) { panic("boom\nline") }
	for _, tc := range []struct {
		name string
		o    Options
		args []string
		code int
		out  string // held by stdout; "": stdout is empty
		err  string // held by stderr; "": not compared
	}{
		{"help", o, []string{"--help"}, 0, "usage: buenzli refresh [--root <dir>]", ""},
		{"-h after a root", o, []string{"--root", p.root, "-h"}, 0, "usage: buenzli refresh", ""},
		{"an unknown option", o, []string{"--bogus"}, 2, "", "unknown argument \"--bogus\"\nusage: "},
		{"a positional", o, []string{p.root}, 2, "", "unknown argument "},
		{"--root=x", o, []string{"--root=" + p.root}, 2, "", "unknown argument "},
		{"no value", o, []string{"--root"}, 2, "", "--root needs a value\nusage: "},
		{"an empty value", o, []string{"--root", ""}, 2, "", "--root needs a value"},
		{"no repository", o, []string{"--root", filepath.Join(p.temp, "missing")}, 2, "", "buenzli refresh: find the Git repository of "},
		{"a panic", panics, []string{"--root", p.root}, 2, "", "buenzli refresh: \"boom\\nline\"\n"},
		{"the branch", o, []string{"--root", p.root}, 0, "Branch: " + branch080 + "\n", ""},
		{"refused", o, []string{"--root", p.root}, 1, "", "buenzli refresh: refused: the branch "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := command(t, tc.o, tc.args...)
			if code != tc.code || !strings.Contains(stdout, tc.out) || tc.out == "" && stdout != "" || !strings.Contains(stderr, tc.err) {
				t.Errorf("Main(%q) = %d, stdout %q, stderr %q, want %d, %q, %q", tc.args, code, stdout, stderr, tc.code, tc.out, tc.err)
			}
		})
	}
}

// Without --root the current folder is the project.
func TestRootIsTheWorkingFolder(t *testing.T) {
	p := newProject(t, ".")
	p.setConfig(t, config(p.playbook, "v0.8.0"))
	p.commit(t, fetchrules.ConfigName)
	t.Chdir(p.root)
	code, stdout, stderr := command(t, p.options())
	if want := "Nothing to do: the pin is at v0.8.0 already.\n"; code != 0 || stdout != want || stderr != "" {
		t.Errorf("Main = %d, %q, %q, want 0 and %q", code, stdout, stderr, want)
	}
	o := p.options()
	o.Version = "0.7.0-rc.1"
	if _, _, stderr := command(t, o); !strings.Contains(stderr, "By hand, in "+p.root+":\n") {
		t.Errorf("stderr of a refusal = %q, want the folder %s named", stderr, p.root)
	}
}

func TestRefusedPrintsSteps(t *testing.T) {
	p := newProject(t, ".")
	p.setConfig(t, config(p.playbook, "main"))
	p.commit(t, fetchrules.ConfigName)
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	want := "buenzli refresh: refused: buenzli.toml pins the commit or branch \"main\", not a release\n" +
		"By hand, in " + p.root + ":\n" +
		"- set ref = \"v0.8.0\" in buenzli.toml\n" +
		"- run `buenzli fetch-rules --root .`\n" +
		"- commit buenzli.toml and .claude/rules/\n"
	if diff := cmp.Diff(want, stderr); diff != "" || code != 1 || stdout != "" {
		t.Errorf("Main = %d, stdout %q, stderr (-want +got):\n%s", code, stdout, diff)
	}
}

// A refusal can quote the project: a value that does not print on one line is quoted.
func TestRefusalEscapesProjectValues(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no folder name with a tab")
	}
	p := newProject(t, "a\tb")
	o := p.options()
	o.Movers = map[string]Mover{"test": &fakeMover{err: &Refused{Reason: "linked\nfolder", Steps: []string{"commit \x1b[1m", "plain"}}}}
	code, stdout, stderr := command(t, o, "--root", p.root)
	want := "buenzli refresh: refused: \"linked\\nfolder\"\n" +
		"By hand, in " + strconv.Quote(p.root) + ":\n" +
		"- \"commit \\x1b[1m\"\n" +
		"- plain\n"
	if diff := cmp.Diff(want, stderr); diff != "" || code != 1 || stdout != "" {
		t.Errorf("Main = %d, stdout %q, stderr (-want +got):\n%s", code, stdout, diff)
	}
}

// A generator that fails leaves the user to upgrade by hand: the line after its error names the
// CHANGELOG of the version. Another failure, a refusal and a cancel do not.
func TestGeneratorFailureNamesTheChangelog(t *testing.T) {
	const line = "buenzli refresh: what an upgrade to v0.8.0 needs is in the \"Upgrading from\" sections of " +
		"https://github.com/Che4ter/agent-buenzli/blob/v0.8.0/CHANGELOG.md\n"
	fails := func(err error) func(*testing.T, context.CancelFunc) (project, Options) {
		return func(t *testing.T, _ context.CancelFunc) (project, Options) {
			return stackProject(t, &fakeMover{pin: "v0.7.0", move: func(Move) (Moved, error) { return Moved{}, err }})
		}
	}
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, context.CancelFunc) (project, Options)
		code    int
		err     string // how stderr starts
		want    bool   // whether it ends with line
	}{
		{"fetch-rules", func(t *testing.T, _ context.CancelFunc) (project, Options) {
			p := newProject(t, ".")
			writeFile(t, filepath.Join(p.root, rulesFolder, "android-c.md"), "mine\n")
			p.commit(t, fetchrules.ConfigName, ".claude")
			return p, p.options()
		}, 2, "buenzli refresh: write the rules of v0.8.0: ", true},
		{"a stack's generator", fails(errors.New("mix failed\nat a line")), 2, "buenzli refresh: \"mix failed\\nat a line\"\n", true},
		{"its own time limit", fails(context.DeadlineExceeded), 2, "buenzli refresh: context deadline exceeded\n", true},
		{"a refusal", fails(&Refused{Reason: "not this one", Steps: []string{"by hand"}}), 1, "buenzli refresh: refused: not this one\n", false},
		{"a cancel", func(t *testing.T, cancel context.CancelFunc) (project, Options) {
			return stackProject(t, &fakeMover{pin: "v0.7.0", move: func(Move) (Moved, error) {
				cancel()
				return Moved{}, context.Canceled
			}})
		}, 2, "buenzli refresh: context canceled\n", false},
		{"a failure before it", func(t *testing.T, _ context.CancelFunc) (project, Options) {
			p := newProject(t, ".")
			p.setConfig(t, "ref = \n")
			p.commit(t, fetchrules.ConfigName)
			return p, p.options()
		}, 2, "buenzli refresh: read the pin: ", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p, o := tc.prepare(t, cancel)
			var out, errb strings.Builder
			code := o.Main(ctx, []string{"--root", p.root}, &out, &errb)
			stderr := errb.String()
			if code != tc.code || out.String() != "" || !strings.HasPrefix(stderr, tc.err) || strings.HasSuffix(stderr, line) != tc.want || strings.Contains(stderr, "CHANGELOG") != tc.want {
				t.Errorf("Main = %d, stdout %q, stderr %q, want %d, a start %q and the CHANGELOG line %v", code, out.String(), stderr, tc.code, tc.err, tc.want)
			}
		})
	}
}

func TestHandChangedFilesAreNamed(t *testing.T) {
	p := newProject(t, ".")
	path := filepath.Join(p.root, rulesFolder, "android-a.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data)+"mine\n")
	p.commit(t, fetchrules.ConfigName, ".claude")
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	const note = "- Changed by hand, now rewritten (read them in the diff): .claude/rules/android-a.md\n"
	if code != 0 || !strings.Contains(stdout, note) {
		t.Errorf("Main = %d, %q, %q, want the report to hold %q", code, stdout, stderr, note)
	}
	if got := refreshtest.Git(t, p.top, "log", "--format=%B", "-1", branch080); !strings.Contains(got, "\n\n"+note) {
		t.Errorf("commit message = %q, want it to hold %q", got, note)
	}
}

// commitBody is the message of the refresh commit of p.
func commitBody(t *testing.T, p project) string {
	t.Helper()
	return strings.TrimRight(refreshtest.Git(t, p.top, "log", "--format=%B", "-1", branch080), "\n")
}

const subject = "Refresh the agent-buenzli rules from v0.7.0 to v0.8.0"

func TestOldVersionLookupFailureIsANote(t *testing.T) {
	p := newProject(t, ".")
	refreshtest.Git(t, p.playbook, "tag", "-d", "v0.7.0")
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	if code != 0 || !strings.Contains(stdout, "- Whether rules were changed by hand is not known: ") {
		t.Errorf("Main = %d, %q, %q, want the branch and the note", code, stdout, stderr)
	}
	// the error names local paths, so it stays out of a commit that may be pushed
	if got, want := commitBody(t, p), subject+"\n\n- Whether rules were changed by hand is not known"; got != want {
		t.Errorf("commit message = %q, want %q", got, want)
	}
}

func TestChangelogFailureIsANote(t *testing.T) {
	p := newProject(t, ".")
	refreshtest.Git(t, p.playbook, "rm", "-q", "CHANGELOG.md")
	refreshtest.Git(t, p.playbook, "commit", "-q", "-m", "no changelog")
	refreshtest.Git(t, p.playbook, "tag", "-f", "v0.8.0")
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	if code != 0 || !strings.Contains(stdout, "- The upgrading sections could not be read: ") || strings.Contains(stdout, "Upgrading, from") {
		t.Errorf("Main = %d, %q, %q, want the branch, the note and no section", code, stdout, stderr)
	}
	if got, want := commitBody(t, p), subject+"\n\n- The upgrading sections could not be read"; got != want {
		t.Errorf("commit message = %q, want %q", got, want)
	}
}

// What the report says about the rules, the workflows and [refresh] comes from the commit.
func TestReportOfARefresh(t *testing.T) {
	p := newProject(t, ".")
	p.setConfig(t, config(p.playbook, "v0.7.0")+"[refresh]\nauto = true\n")
	workflow := filepath.Join(p.top, ".github", "workflows", "ci.yml")
	writeFile(t, workflow, "  run: sh setup/install.sh --version 0.7.0\n")
	p.commit(t, fetchrules.ConfigName, ".github")
	writeFile(t, workflow, "  run: sh setup/install.sh --version 0.6.0\n")
	writeFile(t, filepath.Join(p.playbook, "stacks", "android", "rules", "c.md"), "# C\n\n- **ANDSEC-01** new rule\n")
	writeFile(t, filepath.Join(p.playbook, "CHANGELOG.md"), "## v0.8.0\n\n### Upgrading from 0.7.0\n\nUpdate.\n")
	refreshtest.Git(t, p.playbook, "commit", "-q", "-a", "-m", "rule")
	refreshtest.Git(t, p.playbook, "tag", "-f", "v0.8.0")
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	for _, want := range []string{"\nRules:\n  new: ANDSEC-01\n", "  .github/workflows/ci.yml: run: sh setup/install.sh --version 0.7.0\n",
		"## v0.8.0\n### Upgrading from 0.7.0\n\nUpdate.\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("Main = %d, %q, want stdout to hold %q; it is %q", code, stderr, want, stdout)
		}
	}
	for _, not := range []string{"--version 0.6.0", "[refresh]"} {
		if strings.Contains(stdout, not) {
			t.Errorf("stdout holds %q: %q", not, stdout)
		}
	}
}

// A workflow the report cannot read is named in the notes of the report, not of the commit.
func TestUnreadWorkflowsAreANote(t *testing.T) {
	p := newProject(t, ".")
	writeFile(t, filepath.Join(p.top, ".github", "workflows", "big.yml"), strings.Repeat("x", 1<<21))
	rule := filepath.Join(p.root, rulesFolder, "android-a.md")
	data, err := os.ReadFile(rule)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, rule, string(data)+"mine\n")
	p.commit(t, fetchrules.ConfigName, ".claude", ".github")
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	if code != 0 || !strings.Contains(stdout, "- Not every workflow in .github/workflows could be read") {
		t.Errorf("Main = %d, %q, %q, want the branch and the note", code, stdout, stderr)
	}
	want := subject + "\n\n- Changed by hand, now rewritten (read them in the diff): .claude/rules/android-a.md"
	if got := commitBody(t, p); got != want {
		t.Errorf("commit message = %q, want %q", got, want)
	}
}

// A rules file above the cap leaves the ids out and says so.
func TestRuleIDsThatCannotBeReadAreANote(t *testing.T) {
	p := newProject(t, ".")
	writeFile(t, filepath.Join(p.root, rulesFolder, "own.md"), strings.Repeat("x", 1<<23))
	p.commit(t, fetchrules.ConfigName, ".claude")
	code, stdout, stderr := command(t, p.options(), "--root", p.root)
	if code != 0 || !strings.Contains(stdout, "- The rule ids could not be compared: ") || strings.Contains(stdout, "\nRules:\n") {
		t.Errorf("Main = %d, %q, %q, want the branch and the note", code, stdout, stderr)
	}
}

// A hook or a detector never gets a refresh: it only looks.
func TestNoHookImportsRefresh(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	list := func(args ...string) []string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, goBin, append([]string{"list"}, args...)...)
		cmd.Dir = filepath.Join("..", "..", "..")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list %q: %v", args, err)
		}
		return strings.Fields(string(out))
	}
	const module = "github.com/Che4ter/agent-buenzli/"
	var wired []string
	for _, p := range list("-f", `{{join .Imports "\n"}}`, "./core/go/cmd/buenzli") {
		// the router, the wiring of the movers and Elixir's mover are how the command reaches a refresh
		if strings.HasPrefix(p, module) && p != module+"core/go/cli" && p != module+"core/go/refresh" && !strings.HasSuffix(p, "/mixrefresh") {
			wired = append(wired, p)
		}
	}
	if !slices.Contains(wired, module+"core/go/setup") {
		t.Fatalf("the wiring's imports = %q, want the setup check among them", wired)
	}
	for _, p := range list(append([]string{"-deps"}, wired...)...) {
		if p == module+"core/go/refresh" || strings.HasSuffix(p, "/mixrefresh") {
			t.Errorf("a package of the wiring imports %s", p)
		}
	}
}
