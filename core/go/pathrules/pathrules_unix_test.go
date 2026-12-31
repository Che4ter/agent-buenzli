//go:build !windows

package pathrules

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// bounded runs call and fails the test when it blocks (a FIFO opened for reading would).
func bounded[T any](t *testing.T, call func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- call() }()
	select {
	case v := <-done:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("blocked on a FIFO")
		panic("unreachable")
	}
}

func TestFifoRuleSkipped(t *testing.T) {
	root, logPath := newProject(t, map[string]any{"pipe.md": []string{"**"}, "ok.md": []string{"**"}}, map[string]string{"ok.md": "OK RULE"})
	if err := syscall.Mkfifo(filepath.Join(root, ".claude", "rules", "pipe.md"), 0o644); err != nil {
		t.Skip("no fifo:", err)
	}
	got := bounded(t, func() []string { return handle(t, event(root, "", "lib/a.ex"), env("", nil)) })
	if len(got) != 1 || got[0] == "" {
		t.Fatalf("got %v", got)
	}
	for _, r := range logged(t, logPath) {
		if r["outcome"] == "unreadable_rule" && r["rule"] == "pipe.md" {
			return
		}
	}
	t.Error("the FIFO rule is not logged")
}

func TestFifoGlobTableIsNoMatch(t *testing.T) {
	root, logPath := newProject(t, nil, map[string]string{"a.md": generatedRule("lib/**", "A")})
	if err := syscall.Mkfifo(filepath.Join(root, ".claude", "rules", Table), 0o644); err != nil {
		t.Skip("no fifo:", err)
	}
	if got := bounded(t, func() []string { return Matched(context.Background(), root, []string{"lib/a.ex"}) }); len(got) != 0 {
		t.Errorf("got %v", got)
	}
	for _, r := range logged(t, logPath) {
		if r["outcome"] == "no_table" {
			return
		}
	}
	t.Error("no no_table line")
}

func TestFifoProjectRuleSkipped(t *testing.T) {
	root, logPath := newProject(t, map[string]any{}, map[string]string{"ok.md": own("paths: lib/**", "OK")})
	if err := syscall.Mkfifo(filepath.Join(root, ".claude", "rules", "pipe.md"), 0o644); err != nil {
		t.Skip("no fifo:", err)
	}
	got := bounded(t, func() []string { return Matched(context.Background(), root, []string{"lib/a.ex"}) })
	if len(got) != 1 || got[0] != "ok.md" {
		t.Errorf("got %v", got)
	}
	if reason := skippedProjectRules(t, logPath)["pipe.md"]; reason != "not a file" {
		t.Errorf("pipe.md skipped as %q", reason)
	}
}

func TestBackslashInAProjectRuleNameSkipped(t *testing.T) {
	root, logPath := newProject(t, map[string]any{}, map[string]string{"a\\b.md": own("paths: lib/**", "X"), "ok.md": own("paths: lib/**", "OK")})
	if got := Matched(context.Background(), root, []string{"lib/a.ex"}); len(got) != 1 || got[0] != "ok.md" {
		t.Errorf("got %v", got)
	}
	if reason := skippedProjectRules(t, logPath)["a\\b.md"]; reason != "invalid name" {
		t.Errorf("skipped as %q", reason)
	}
}
