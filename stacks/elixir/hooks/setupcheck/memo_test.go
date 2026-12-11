package setupcheck

import (
	"context"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// TestOneSetupRunWalksTheRootOnce: the five Elixir detectors of one setup run share one root
// walk and one read of each rule file.
func TestOneSetupRunWalksTheRootOnce(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), plain)
	write(t, filepath.Join(p, ".claude", "rules", "liveview.md"), generatedHeader+" x -->\n# LiveView\n")
	if out, err := exec.Command("git", "init", "-q", p).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	var mu sync.Mutex
	counts := map[string]int{}
	ctx := withTracer(context.Background(), func(kind, path string) {
		mu.Lock()
		defer mu.Unlock()
		counts[kind+" "+path]++
	})
	var list []any
	for _, name := range []string{"package", "config", "rules", "version", "ci"} {
		list = append(list, map[string]any{"id": "elixir." + name, "stack": "elixir", "detect": "elixir." + name,
			"scope": "project", "optional": false, "requires": []any{}, "message": "m", "fix": "f", "options": versionOptions()})
	}
	ev := model.Event{Kind: "session_start", Harness: "claude", Start: p, Cwd: p, Root: p, Source: "startup"}
	env := model.HookEnv{PluginRoot: "/p/hooks", Options: model.NewOptions(map[string]any{"setup_items": list}),
		Stacks: []string{"elixir"}, StackRoots: map[string]string{"elixir": p}, Budget: model.Budget{Unit: "utf16", Max: 10000}}
	_, _ = setup.Handler(setup.Options{Detectors: Detectors()})(ctx, ev, env)
	walks, reads := 0, 0
	for k, n := range counts {
		switch {
		case k[:5] == "walk ":
			walks += n
		case n != 1:
			t.Errorf("%s: %d reads in one run, want 1", k, n)
		default:
			reads++
		}
	}
	if walks != 1 || reads != 1 {
		t.Errorf("walks %d, rule files read %d, want 1 and 1: %v", walks, reads, counts)
	}
}
