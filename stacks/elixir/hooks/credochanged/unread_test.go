package credochanged

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
)

// warning is a mix script line that prints Credo's warning for lib/a.ex on stderr.
func warning(text string) string {
	return "printf 'info: " + text + ":\\n\\n   1) lib/a.ex\\n\\n' >&2\n"
}

const (
	timedOut = "Some source files were not parsed in the time allotted"
	invalid  = "Some source files could not be parsed correctly and are excluded"
)

// TestUnreadFileIsNotClean: Credo leaves a file out with exit 0 and an empty report; the hook says
// so with and without the package's check, and logs no check.
func TestUnreadFileIsNotClean(t *testing.T) {
	check := credoIssue{Check: raw(`"Buenzli.Credo.UnreadSourceFile"`), LineNo: raw("null"), Message: raw(`"m"`)}
	for _, tc := range []struct{ name, mix, reason string }{
		{"timeout, without the check", warning(timedOut) + report(), "parse timeout"},
		{"timeout, with the check", warning(timedOut) + report(check), "parse timeout"},
		{"syntax error, without the check", warning(invalid) + report(), "it does not parse"},
		{"the check's issue alone", report(issue("Other", 1, "m"), check), "Credo did not read it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			s.mix(tc.mix)
			env := model.HookEnv{DataDir: t.TempDir()}
			want := "Not checked (" + tc.reason + "): lib/a.ex"
			for n := range 2 { // told again: each edit went unchecked
				d := handleIn(s, env)
				if len(d.Block) != 0 || len(d.Context) != 1 || d.Context[0] != want {
					t.Errorf("handle %d = %v, want the one context line %q", n+1, d, want)
				}
			}
			for _, e := range s.logEntries(t) {
				if e["outcome"] != "unread" || e["reason"] != tc.reason || e["file"] != "lib/a.ex" || e["runner"] != "mix" {
					t.Errorf("log = %v, want outcome unread with the reason %q", e, tc.reason)
				}
			}
		})
	}
}

// TestUnreadFileOnChangedLines: the line comes also when only some lines changed, where an issue
// without a line number is dropped.
func TestUnreadFileOnChangedLines(t *testing.T) {
	s := newSandbox(t)
	s.mix(warning(timedOut) + report())
	d := s.handle(model.PostEdit, model.EditedFile{Path: s.target, NewTexts: []string{"end"}})
	if len(d.Context) != 1 || d.Context[0] != "Not checked (parse timeout): lib/a.ex" {
		t.Errorf("handle = %v, want the not-checked line", d)
	}
}

// TestOtherWarningsAreNoUnreadFile: what else a run prints on stderr leaves its report in force.
func TestOtherWarningsAreNoUnreadFile(t *testing.T) {
	s := newSandbox(t)
	s.mix(warning("some checks were skipped") + report(issue("Other", 1, "m")))
	d := handleIn(s, model.HookEnv{})
	if len(d.Context) != 1 || !strings.Contains(d.Context[0], "lib/a.ex:1: [Other] m") {
		t.Errorf("handle = %v, want the issue", d)
	}
}

// TestUnreadLineUsesTheRoom: the line counts against the room the files of a call share, and a
// line that does not fit is not sent.
func TestUnreadLineUsesTheRoom(t *testing.T) {
	line := "Not checked (parse timeout): lib/a.ex"
	budget := model.Budget{Max: 10_000, Unit: model.Bytes}
	for _, tc := range []struct {
		name  string
		room  int
		lines int
	}{
		{"no room", len(line) - 1, 0},
		{"room for one", len(line), 1},
		{"one short of two", 2*len(line) + len(pieceSeparator) - 1, 1},
		{"room for two", 2*len(line) + len(pieceSeparator), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			s.mix(warning(timedOut) + report())
			ev := model.Event{Kind: model.PostEdit, Edits: []model.EditedFile{whole(s.target), whole(s.target)}}
			d := handled(t)(s.hook.handle(t.Context(), ev, model.HookEnv{Budget: budget, Room: tc.room}))
			if len(d.Context) != tc.lines {
				t.Errorf("room %d: %d lines, want %d: %v", tc.room, len(d.Context), tc.lines, d.Context)
			}
		})
	}
}

// TestTemplateIsRead: Credo names every .heex file as one it cannot parse; the package's checks
// read it themselves, so the warning is no news and the issues of the report count.
func TestTemplateIsRead(t *testing.T) {
	for _, tc := range []struct{ name, mix, want string }{
		{"a hit", warning(invalid) + report(issue("NoInlineStyle", 1, "style")), "lib/a.html.heex:1: [NoInlineStyle] style"},
		{"clean", warning(invalid) + report(), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			s.target = filepath.Join(s.root, "lib", "a.html.heex")
			if err := os.WriteFile(s.target, []byte("<p>x</p>\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			s.mix(tc.mix)
			d := handleIn(s, model.HookEnv{DataDir: t.TempDir()})
			if got := strings.Join(d.Context, "\n"); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Errorf("handle = %q, want %q", got, tc.want)
			}
			entries := s.logEntries(t)
			if len(entries) != 1 || entries[0]["outcome"] != "checked" || entries[0]["file"] != "lib/a.html.heex" {
				t.Errorf("log = %v, want lib/a.html.heex checked", entries)
			}
		})
	}
}

// TestTemplateKeepsNoIssueOfCredoItself: a template whose text is Elixir too, such as
// {@inner_content}, is read by Credo's own checks, which know nothing of templates. Their issues
// count for an Elixir file only; those of the package and of the project count for both.
func TestTemplateKeepsNoIssueOfCredoItself(t *testing.T) {
	own := func(check string) credoIssue {
		return credoIssue{Check: raw(`"` + check + `"`), LineNo: raw("1"), Message: raw(`"m"`)}
	}
	issues := report(own("Credo.Check.Readability.TrailingWhiteSpace"), own("Buenzli.Credo.NoInlineStyle"), own("Demo.Checks.Title"), own("Credo.Check.Demo.Slots"))
	for _, tc := range []struct {
		file string
		want []string
		n    float64
		drop any // the log's count of issues left out, nil for none
	}{
		{"a.html.heex", []string{"NoInlineStyle", "Title", "Slots"}, 3, 1.0},
		{"a.ex", []string{"TrailingWhiteSpace", "NoInlineStyle", "Title", "Slots"}, 4, nil},
	} {
		t.Run(tc.file, func(t *testing.T) {
			s := newSandbox(t)
			s.target = filepath.Join(s.root, "lib", tc.file)
			if err := os.WriteFile(s.target, []byte("{@inner_content}  \n"), 0o600); err != nil {
				t.Fatal(err)
			}
			s.mix(issues)
			d := handleIn(s, model.HookEnv{DataDir: t.TempDir()})
			var lines []string
			for _, check := range tc.want {
				lines = append(lines, "lib/"+tc.file+":1: ["+check+"] m")
			}
			if want := advisoryPrefix + strings.Join(lines, "\n"); len(d.Context) != 1 || d.Context[0] != want {
				t.Errorf("handle = %q, want %q", d.Context, want)
			}
			if entries := s.logEntries(t); len(entries) != 1 || entries[0]["issues"] != tc.n || entries[0]["dropped"] != tc.drop {
				t.Errorf("log = %v, want %v issues, dropped %v", entries, tc.n, tc.drop)
			}
		})
	}
}

// TestTemplateOfAnOldPackageInAnUmbrella: Credo runs in the app, mix.lock lies at the umbrella root.
func TestTemplateOfAnOldPackageInAnUmbrella(t *testing.T) {
	s := newSandbox(t)
	app := filepath.Join(s.root, "apps", "web")
	s.target = filepath.Join(app, "lib", "a.html.heex")
	if err := os.MkdirAll(filepath.Dir(s.target), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		s.target:                          "<p>x</p>\n",
		filepath.Join(app, "mix.exs"):     "defmodule Web.MixProject do\nend\n",
		filepath.Join(s.root, "mix.exs"):  "defmodule Demo.MixProject do\n  def project, do: [apps_path: \"apps\"]\nend\n",
		filepath.Join(s.root, "mix.lock"): `  "buenzli_elixir": {:git, "https://example.invalid/r.git", "0123456789abcdef0123456789abcdef01234567", [tag: "v0.8.0"]},` + "\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.mix(report())
	handleIn(s, model.HookEnv{DataDir: t.TempDir()})
	if entries := s.logEntries(t); len(entries) != 1 || entries[0]["outcome"] != "unread" || entries[0]["file"] != "lib/a.html.heex" {
		t.Errorf("log = %v, want lib/a.html.heex unread", entries)
	}
}

// TestTemplateOfAnOldPackageIsNotChecked: the package reads .heex files from 0.9.0 on. With an older
// one an empty report says nothing about a template, and the log says so; the setup check tells the
// user about the old package. A pin that names no version leaves the entry as it is.
func TestTemplateOfAnOldPackageIsNotChecked(t *testing.T) {
	lock := func(pin string) string {
		return `  "buenzli_elixir": {:git, "https://example.invalid/r.git", "0123456789abcdef0123456789abcdef01234567", [` + pin + "]},\n"
	}
	credo := credoIssue{Check: raw(`"Credo.Check.Readability.TrailingWhiteSpace"`), LineNo: raw("1"), Message: raw(`"m"`)}
	const old = "the package before 0.9.0 reads no .heex file"
	for _, tc := range []struct {
		name, lock, file, mix string
		outcome               string
		reason                any
	}{
		{"0.8", lock(`tag: "v0.8.0"`), "a.html.heex", report(), "unread", old},
		{"0.8 with an issue of Credo itself", lock(`tag: "v0.8.0"`), "a.html.heex", report(credo), "unread", old},
		{"0.8 with an issue", lock(`tag: "v0.8.0"`), "a.html.heex", report(issue("Other", 1, "m")), "checked", nil},
		{"0.8, an Elixir file", lock(`tag: "v0.8.0"`), "a.ex", report(), "checked", nil},
		{"0.9", lock(`tag: "v0.9.0"`), "a.html.heex", report(), "checked", nil},
		{"a branch", lock(`branch: "main"`), "a.html.heex", report(), "checked", nil},
		{"no lock", "", "a.html.heex", report(), "checked", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSandbox(t)
			s.target = filepath.Join(s.root, "lib", tc.file)
			for path, text := range map[string]string{s.target: "<p>x</p>\n", filepath.Join(s.root, "mix.lock"): tc.lock} {
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s.mix(tc.mix)
			handleIn(s, model.HookEnv{DataDir: t.TempDir()})
			entries := s.logEntries(t)
			if len(entries) != 1 || entries[0]["outcome"] != tc.outcome || entries[0]["reason"] != tc.reason {
				t.Errorf("log = %v, want one entry with outcome %s, reason %v", entries, tc.outcome, tc.reason)
			}
		})
	}
}

// TestDrainKeepsTemplates: a queued template waits for the run that holds the lock like a queued
// Elixir file; a file of another kind is dropped.
func TestDrainKeepsTemplates(t *testing.T) {
	s := newSandbox(t)
	queue := queueOf(s)
	if err := os.MkdirAll(filepath.Dir(queue), 0o755); err != nil {
		t.Fatal(err)
	}
	template, other := filepath.Join(s.root, "lib", "a.html.heex"), filepath.Join(s.root, "lib", "a.css")
	for _, p := range []string{template, other, s.target} {
		if err := projlock.Enqueue(t.Context(), queue, p); err != nil {
			t.Fatal(err)
		}
	}
	got, ok := drain(t.Context(), s.root, queue, nil)
	if want := []string{template, s.target}; !ok || !slices.Equal(got, want) {
		t.Errorf("drain = %v, %v, want %v, true", got, ok, want)
	}
}
