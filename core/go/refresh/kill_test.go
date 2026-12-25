package refresh

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
)

// The process TestKillLeavesUserState kills reads its project and the step it stops at here.
const (
	killRoot = "REFRESH_TEST_ROOT"
	killTemp = "REFRESH_TEST_TEMP"
	killStep = "REFRESH_TEST_STEP"
)

// TestKilledRefresh is no test: it is the refresh that TestKillLeavesUserState kills.
func TestKilledRefresh(t *testing.T) {
	root := os.Getenv(killRoot)
	if root == "" {
		t.Skip("started by TestKillLeavesUserState")
	}
	o := Options{Version: "0.8.0", TempDir: os.Getenv(killTemp)}
	o.After = at(Step(os.Getenv(killStep)), func() {
		fmt.Println("\nat the step")
		time.Sleep(time.Minute) // the kill ends it
	})
	_, err := o.Run(t.Context(), root, io.Discard)
	t.Errorf("Run = %v, want the process killed before", err)
}

func TestKillLeavesUserState(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		t.Run(string(step), func(t *testing.T) {
			p := newProject(t, ".")
			before := refreshtest.Snapshot(t, p.top)
			cmd := exec.CommandContext(t.Context(), self, "-test.run=^TestKilledRefresh$")
			cmd.Env = append(os.Environ(), killRoot+"="+p.root, killTemp+"="+p.temp, killStep+"="+string(step))
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			var printed strings.Builder
			reached := false
			for lines := bufio.NewScanner(out); !reached && lines.Scan(); {
				reached = lines.Text() == "at the step"
				printed.WriteString(lines.Text() + "\n")
			}
			killErr := cmd.Process.Kill()
			_ = cmd.Wait() // the error of a killed process
			if !reached || killErr != nil {
				t.Fatalf("the refresh did not stop at the step (kill: %v):\n%s", killErr, &printed)
			}

			if step == StepBranchMade {
				p.unchanged(t, before, Result{Branch: branch080})
				return
			}
			p.unchanged(t, before, Result{})
			got, err := p.options().Run(t.Context(), p.root, io.Discard)
			if err != nil || got.Branch != branch080 {
				t.Errorf("Run after the kill = %+v, %v, want the branch", got, err)
			}
			p.unchanged(t, before, got)
		})
	}
}
