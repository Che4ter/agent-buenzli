package clippycommit

import (
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/explain"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

func TestCommitExplain(t *testing.T) {
	root, _, s := single(t, "lib")
	logs := logLines(t)
	report := func(ev model.Event) string {
		rep := explain.New()
		if got := handleEvent(t.Context(), t, hook{Seams: cargoproj.Seams{Run: s.run}}, ev, model.HookEnv{Explain: rep, DataDir: t.TempDir()}); len(got) != 0 {
			t.Errorf("explain decided %q", got)
		}
		return rep.String()
	}
	got := report(commit(root, "git commit -m x"))
	for _, part := range []string{"budget: 30s", "git commit in: " + root, "file: src/lib.rs, 1 changed line", "workspace: " + root,
		"would run: cargo clippy --offline --locked --keep-going --message-format=json", "(not run by explain)"} {
		if !strings.Contains(got, part) {
			t.Errorf("explain = %s\nwant %q in it", got, part)
		}
	}
	if got := report(commit(root, "git status")); !strings.Contains(got, "decision: skip, the command runs no git commit") {
		t.Errorf("explain of no commit = %s", got)
	}
	if got := report(commit(t.TempDir(), "git commit")); !strings.Contains(got, "decision: skip, not in a Git worktree") {
		t.Errorf("explain outside Git = %s", got)
	}
	if recs := logs(); len(s.calls) != 0 || len(recs) != 0 {
		t.Errorf("explain ran %v and logged %v, want neither", s.calls, recs)
	}
}
