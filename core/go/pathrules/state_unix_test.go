//go:build !windows

package pathrules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// TestRuleWithANameThatIsNoUTF8IsSentOnce: a file name on Unix is any bytes (here Latin-1 "é").
func TestRuleWithANameThatIsNoUTF8IsSentOnce(t *testing.T) {
	for _, c := range []struct{ name, file string }{{"utf-8", "caf\u00e9.md"}, {"latin-1", "caf\xe9.md"}} {
		t.Run(c.name, func(t *testing.T) {
			root, _ := newProject(t, map[string]any{}, nil)
			path := filepath.Join(root, ".claude", "rules", c.file)
			if err := os.WriteFile(path, []byte(own("paths: lib/**", "OWN")), 0o644); err != nil {
				t.Skip("the file system takes no such name:", err)
			}
			e := env(t.TempDir(), nil)
			if got := handle(t, event(root, "s1", "lib/x.ex"), e); len(got) != 1 {
				t.Errorf("first edit sent %q, want the rule", got)
			}
			if got := handle(t, event(root, "s1", "lib/x.ex"), e); len(got) != 0 {
				t.Errorf("same edit again sent %q, want nothing", got)
			}
		})
	}
}

// TestNamedRuleWithANameThatIsNoUTF8IsSentLater: a rule that makes room for the line naming the next one
// does not count as sent.
func TestNamedRuleWithANameThatIsNoUTF8IsSentLater(t *testing.T) {
	root, _ := newProject(t, map[string]any{}, nil)
	for _, file := range []string{"caf\xe9.md", "d.md"} {
		if err := os.WriteFile(filepath.Join(root, ".claude", "rules", file), []byte(own("paths: lib/**", "OWN")), 0o644); err != nil {
			t.Skip("the file system takes no such name:", err)
		}
	}
	e := env(t.TempDir(), nil)
	e.Budget = model.Budget{Unit: model.Bytes, Max: 10000}
	e.Room = len(block("caf\xe9.md", own("paths: lib/**", "OWN")))
	if got := handle(t, event(root, "s1", "lib/x.ex"), e); len(got) != 1 || strings.Contains(got[0], "OWN") {
		t.Errorf("edit with room for one rule sent %q, want both only named", got)
	}
	e.Room = 10000
	if got := handle(t, event(root, "s1", "lib/x.ex"), e); len(got) != 2 {
		t.Errorf("edit with ample room sent %q, want both rules", got)
	}
}
