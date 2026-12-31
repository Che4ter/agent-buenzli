//go:build unix

package toolrun

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/proctree"
	"github.com/Che4ter/agent-buenzli/core/go/proctree/proctreetest"
)

// fakeScript writes a shell script that stands for a tool. It returns the call that runs it and the
// file its "note" lines write process ids to. The shell reads the script, so tests that run in
// parallel need no PATH of their own and never start a file that was just written.
func fakeScript(t *testing.T, body string) (c Call, pids string) {
	t.Helper()
	dir := t.TempDir()
	pids = filepath.Join(dir, "pids")
	script := filepath.Join(dir, "tool")
	if err := os.WriteFile(script, []byte("note() { echo \"$1\" >>'"+pids+"'; }\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return Call{Name: "/bin/sh", Args: []string{script}, MaxOut: 100, Scope: proctree.Group}, pids
}

// noted is the process ids the fake wrote; it kills those still alive when the test ends.
func noted(t *testing.T, file string) []int {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the fake tool noted no process: %v", err)
	}
	var pids []int
	for _, field := range strings.Fields(string(raw)) {
		pid, err := strconv.Atoi(field)
		if err != nil || pid <= 1 {
			t.Fatalf("bad process id %q", field)
		}
		pids = append(pids, pid)
	}
	t.Cleanup(func() {
		for _, pid := range pids {
			if t.Failed() {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return pids
}

// gone reports whether kill(pid, 0) fails within five seconds: no such process, or, for a negative
// pid, no process in the group. A killed orphan stays until its new parent reaps it.
func gone(pid int) bool {
	for range 100 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func TestRunEndsTheGroup(t *testing.T) {
	cases := []struct {
		name, body string
		line       bool
	}{
		{name: "a child sleeps", body: "note $$\nsleep 60 &\nnote $!\nwait\n"},
		{name: "a grandchild sleeps", body: "note $$\nsh -c 'sleep 60 & echo $!; wait' >\"$0.sub\" &\nnote $!\nsleep 0.2\nnote $(cat \"$0.sub\")\nwait\n"},
		{name: "a child writes without end", body: "note $$\nyes &\nnote $!\nwait\n"},
		{name: "lines without end", body: "note $$\nyes &\nnote $!\nwait\n", line: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, file := fakeScript(t, tc.body)
			if tc.line {
				c.Line = func([]byte) {}
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			start := time.Now()
			out, err := Run(ctx, c)
			took := time.Since(start)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Run = %v, want context.DeadlineExceeded", err)
			}
			// Under the 2 s the pipes are waited for: nothing of the group still holds them.
			if took >= 2500*time.Millisecond {
				t.Errorf("Run took %v after a deadline of 1s", took)
			}
			if len(out.Stdout) > 100 {
				t.Errorf("Run kept %d bytes, want at most 100", len(out.Stdout))
			}
			pids := noted(t, file)
			for _, pid := range pids {
				if !gone(pid) {
					t.Errorf("process %d is alive after the deadline", pid)
				}
			}
			if !gone(-pids[0]) {
				t.Errorf("the group %d still has a process", pids[0])
			}
		})
	}
}

// TestRunChildLeavesAProcess: a child that ends by itself and leaves a process holding its pipes is
// its own exit, not an error, and the pipes are not waited for until that process ends.
func TestRunChildLeavesAProcess(t *testing.T) {
	for _, code := range []int{0, 3} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			t.Parallel()
			c, file := fakeScript(t, "sleep 30 &\nnote $!\necho ok\nexit "+strconv.Itoa(code)+"\n")
			start := time.Now()
			out, err := Run(t.Context(), c)
			if took := time.Since(start); took < time.Second || took > 5*time.Second {
				t.Errorf("Run took %v, want about the 2s the pipes are waited for", took)
			}
			for _, pid := range noted(t, file) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			if err != nil || out.Code != code || string(out.Stdout) != "ok\n" {
				t.Errorf("Run = code %d, stdout %q, %v, want %d, ok, nil", out.Code, out.Stdout, err, code)
			}
		})
	}
}

// TestRunDeadlineWhilePipesAreAwaited: ctx ends after the child exited with 0 and before its pipes
// are closed; the run counts as ended by ctx.
func TestRunDeadlineWhilePipesAreAwaited(t *testing.T) {
	t.Parallel()
	c, file := fakeScript(t, "sleep 30 &\nnote $!\necho ok\nexit 0\n")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	out, err := Run(ctx, c)
	for _, pid := range noted(t, file) {
		if syscall.Kill(pid, syscall.SIGKILL) != nil {
			t.Errorf("the process %d the child left behind is gone", pid)
		}
	}
	if !errors.Is(err, context.DeadlineExceeded) || out.Code != -1 || string(out.Stdout) != "ok\n" {
		t.Errorf("Run = code %d, stdout %q, %v, want -1, ok, context.DeadlineExceeded", out.Code, out.Stdout, err)
	}
}

func TestRunChildKilledBySignal(t *testing.T) {
	c, _ := fakeScript(t, "echo ok\nkill -KILL $$\n")
	out, err := Run(t.Context(), c)
	if err != nil || out.Code != -1 || out.Status != "signal: killed" || string(out.Stdout) != "ok\n" {
		t.Errorf("Run = code %d, %q, stdout %q, %v, want -1, signal: killed, ok, nil", out.Code, out.Status, out.Stdout, err)
	}
}

// TestRunNoStderrWaitsOnlyForStdout: a process that holds nothing but the stderr that nobody reads is
// not waited for.
func TestRunNoStderrWaitsOnlyForStdout(t *testing.T) {
	c, file := fakeScript(t, "sleep 30 >/dev/null &\nnote $!\necho ok\necho lost >&2\n")
	c.NoStderr = true
	start := time.Now()
	out, err := Run(t.Context(), c)
	took := time.Since(start)
	for _, pid := range noted(t, file) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	if err != nil || string(out.Stdout) != "ok\n" || len(out.Stderr) != 0 || took > time.Second {
		t.Errorf("Run = stdout %q, stderr %q, %v after %v, want ok, nothing, nil at once", out.Stdout, out.Stderr, err, took)
	}
}

func TestRunNotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if out, err := Run(t.Context(), Call{Name: "tool"}); !errors.Is(err, exec.ErrNotFound) || out.Code != -1 {
		t.Errorf("Run = code %d, %v, want -1, exec.ErrNotFound", out.Code, err)
	}
}

// TestRunCtrlC: a child of the caller's group that a Ctrl-C ended before the caller was cancelled
// counts as cancelled.
func TestRunCtrlC(t *testing.T) {
	c, _ := fakeScript(t, "exit 3\n")
	c.Scope = proctree.Process
	if out, err := Run(proctreetest.CancelAfter(t), c); !errors.Is(err, context.Canceled) || out.Code != -1 {
		t.Errorf("Run = code %d, %v, want -1, context.Canceled", out.Code, err)
	}
}
