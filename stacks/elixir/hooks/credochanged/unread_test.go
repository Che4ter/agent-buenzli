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
