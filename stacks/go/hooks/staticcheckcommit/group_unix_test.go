//go:build unix

package staticcheckcommit

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// TestHandleKillsGrandchildrenAtTheBudget: staticcheck's own children end with it at the deadline.
func TestHandleKillsGrandchildrenAtTheBudget(t *testing.T) {
	unixOnly(t)
	marker := filepath.Join(t.TempDir(), "child.pid")
	bin(t, map[string]string{"staticcheck": "sleep 60 &\necho $! > '" + marker + "'\nwait\n"})
	logLines(t)
	root := commitRepo(t)
	env := model.HookEnv{DataDir: t.TempDir(), Options: model.NewOptions(map[string]any{"budget_ms": 2000})}
	if _, err := Handler()(t.Context(), preShell(root, "git commit -m x"), env); err != nil {
		t.Fatal(err)
	}
	pid := readPID(t, marker)
	for range 50 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("the grandchild of staticcheck survived the budget")
}

// readPID is the process id the fake tool wrote to marker, polled for up to two seconds.
func readPID(t *testing.T, marker string) int {
	t.Helper()
	for range 20 {
		if raw, err := os.ReadFile(marker); err == nil && strings.HasSuffix(string(raw), "\n") {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				return pid
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no process id in %s: the fake tool never ran", marker)
	return 0
}
