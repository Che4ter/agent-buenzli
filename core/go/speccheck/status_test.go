package speccheck

import (
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
)

func TestSpecStatus(t *testing.T) {
	cases := []struct {
		name  string
		data  string
		state string
		ok    bool
	}{
		{"history", "> **Status (2026-01-01):** history — shipped in v0.4.0\n\n# T\n", "history", true},
		{"current draft", "> **Status (2026-01-01):** current — draft\nSpec review: none\n", "current", true},
		{"anchor", "> **Status (2026-12-09, v0.5.0):** current — draft\n", "current", true},
		{"crlf", "> **Status (2026-01-01):** history — superseded\r\n\r\n# T\r\n", "history", true},
		{"bom", "\xef\xbb\xbf> **Status (2026-01-01):** history — shipped\n", "history", true},
		{"leading blank lines", "\n  \r\n> **Status (2026-01-01):** history\n", "history", true},
		{"old form", "Status: Draft\n\n# T\n", "", false},
		{"line 3", "# T\n\n> **Status (2026-01-01):** history — shipped\n", "", false},
		{"unknown state word", "> **Status (2026-01-01):** current — parked\n", "current", true},
		{"no state", "> **Status (2026-01-01):** parked\n", "", false},
		{"state prefix only", "> **Status (2026-01-01):** historyish\n", "", false},
		{"empty", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state, ok := SpecStatus([]byte(c.data))
			if state != c.state || ok != c.ok {
				t.Errorf("%s: got (%q, %v), want (%q, %v)", c.name, state, ok, c.state, c.ok)
			}
		})
	}
}

func TestHistorySpecSkipped(t *testing.T) {
	data := []byte("> **Status (2026-01-01):** history — shipped in v0.4.0\nSpec review: approved\n\n# Old feature\n\nNo flow section.\n")
	fs, notes, err := Options{}.checkSpecData(t.Context(), t.TempDir(), "docs/specs/old.md", data, true, DefaultGlobs(), nil)
	if err != nil || len(fs) != 0 {
		t.Fatalf("findings %v err %v", fs, err)
	}
	if len(notes) != 1 || notes[0].Text != "skipped: history spec" || notes[0].Rel != "docs/specs/old.md" {
		t.Fatalf("notes %v", notes)
	}
}

func TestUnknownStateChecked(t *testing.T) {
	data := []byte("> **Status (2026-01-01):** current — parked\nSpec review: none\n\n# Parked feature\n\nNo flow section.\n")
	fs, notes, err := Options{}.checkSpecData(t.Context(), t.TempDir(), "docs/specs/p.md", data, true, DefaultGlobs(), nil)
	if err != nil || len(fs) != 1 || fs[0].Rule != "SPEC-01" || len(notes) != 0 {
		t.Fatalf("findings %v notes %v err %v", fs, notes, err)
	}
}

func TestGlobsOfUI(t *testing.T) {
	no, yes := false, true
	for _, c := range []struct {
		name string
		ui   *bool
		want bool
	}{{"absent", nil, false}, {"false", &no, true}, {"true", &yes, false}} {
		t.Run(c.name, func(t *testing.T) {
			if got := GlobsOf(&fetchrules.SpecTable{UI: c.ui}).NoUI; got != c.want {
				t.Errorf("GlobsOf(ui %v).NoUI = %v, want %v", c.ui, got, c.want)
			}
		})
	}
}
