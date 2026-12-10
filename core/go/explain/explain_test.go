package explain

import (
	"strings"
	"testing"
)

func TestReportOrderAndIndent(t *testing.T) {
	r := New()
	r.Section("project")
	r.Line(1, "root: %s", "/tmp/demo_app")
	r.Section("hooks")
	r.Hook(1, "digest", "core.digest", "core")
	r.Line(2, "digest: %s", "none")
	want := "project\n  root: /tmp/demo_app\n\nhooks\n  1. digest (core.digest, stack core)\n    digest: none\n"
	if got := r.String(); got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}

func TestOutputIsAttributedToTheCurrentHook(t *testing.T) {
	r := New()
	r.Hook(1, "a", "core.a", "core")
	r.Output(10)
	r.Output(5)
	r.Hook(2, "b", "core.b", "core")
	r.Output(7)
	r.Hook(3, "c", "core.c", "core") // says nothing
	got := r.Pieces()
	if len(got) != 2 || got[0] != (Piece{"a", 15}) || got[1] != (Piece{"b", 7}) {
		t.Fatalf("pieces %v", got)
	}
}

func TestNilReportIsSafe(t *testing.T) {
	var r *Report
	r.Section("x")
	r.Line(1, "y")
	r.Output(3)
	if r.String() != "" || r.Pieces() != nil || r.Enabled() {
		t.Fatal("a nil report must be inert")
	}
}

func TestLineKeepsMultilineIndented(t *testing.T) {
	r := New()
	r.Line(1, "a\nb")
	if got := r.String(); !strings.HasPrefix(got, "  a\n  b\n") {
		t.Fatalf("got %q", got)
	}
}
