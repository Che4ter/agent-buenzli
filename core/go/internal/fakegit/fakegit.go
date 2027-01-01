// Package fakegit puts a fake `git` first on PATH for tests of the timeout and failure paths. The shim
// is a copy of the test binary: its init sees the FAKEGIT_SPEC variable and a program name of git, applies
// the rules and otherwise defers to the real git. That runs the same on Linux and Windows (a shell
// script shim cannot run on Windows) and needs no build step.
package fakegit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Rule acts when Sub is one of the git arguments ("*" matches every call).
type Rule struct {
	Sub   string // git subcommand to match, or "*"
	Once  string // when set: act on the first matching call only, which makes this file
	Exit  int    // when not 0: exit with this code, without running git
	Print string // when set: write this to stdout first (output of a git that then hangs)
	// Printed, when set: make this empty file once Print is written. A test that ends the git must wait for
	// it: how long a program takes to start says nothing, least of all on Windows.
	Printed string
	Sleep   time.Duration // sleep this long first (a hanging git), then continue
	// SleepAfter: sleep this long after the real git is done (a git killed when its work is done)
	SleepAfter time.Duration
	Log        string // when set: append the arguments, one line per call, to this file
	// ChildPID, when set: start `sleep 47` as a child (POSIX tests only), write its PID to this file, then go on
	ChildPID string
	// ChildKeepsStdout: the ChildPID child inherits the fake git's stdout (it holds the pipe the caller
	// reads) instead of writing to the null device
	ChildKeepsStdout bool
}

type spec struct {
	Real  string
	Rules []Rule
}

const env = "FAKEGIT_SPEC"

// slowStart is the variable that makes every shim wait this long (a Go duration) before it does
// anything: a machine on which a program starts slowly, as a Windows runner in CI. A test that gives
// the shim a fixed time to start fails then (the suite "go: slow Git" of scripts/check).
const slowStart = "FAKEGIT_SLOW_START"

func init() {
	raw := os.Getenv(env)
	if raw == "" || len(os.Args) == 0 {
		return
	}
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe")
	if base != "git" {
		return
	}
	os.Exit(run(raw, os.Args[1:]))
}

func run(raw string, args []string) int {
	// leave the PID in the shim's folder: when the folder cannot be removed, the cleanup says which
	// shims were started and whether they are still alive (a diagnostic for CI, no behaviour)
	if self, err := os.Executable(); err == nil {
		_ = os.WriteFile(filepath.Join(filepath.Dir(self), fmt.Sprintf("pid-%d", os.Getpid())), nil, 0o644) // a diagnostic marker; the test notices a missing one
	}
	var s spec
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		fmt.Fprintln(os.Stderr, "fakegit:", err)
		return 99
	}
	if d, err := time.ParseDuration(os.Getenv(slowStart)); err == nil {
		sleepAway(d)
	}
	var after time.Duration
	for _, r := range s.Rules {
		if r.Sub != "*" && !slices.Contains(args, r.Sub) {
			continue
		}
		if r.Once != "" {
			f, err := os.OpenFile(r.Once, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				continue
			}
			_ = f.Close() // empty: only its name counts
		}
		if r.Log != "" {
			if f, err := os.OpenFile(r.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				_, _ = fmt.Fprintln(f, strings.Join(args, " ")) // a missing log line fails the test that reads the log
				_ = f.Close()                                   // as above
			}
		}
		if r.ChildPID != "" {
			child := exec.Command("sleep", "47")
			if r.ChildKeepsStdout {
				child.Stdout = os.Stdout
			}
			if err := child.Start(); err == nil {
				_ = os.WriteFile(r.ChildPID, []byte(strconv.Itoa(child.Process.Pid)), 0o644) // a missing pid file fails the test that reads it
			}
		}
		if r.Print != "" {
			_, _ = os.Stdout.WriteString(r.Print) // a closed stdout fails the test that compares the output
		}
		if r.Printed != "" {
			_ = os.WriteFile(r.Printed, nil, 0o600) // a missing file fails the test that waits for it
		}
		if r.Sleep > 0 {
			sleepAway(r.Sleep)
		}
		if r.Exit != 0 {
			return r.Exit
		}
		after = max(after, r.SleepAfter)
	}
	defer func() {
		if after > 0 {
			sleepAway(after)
		}
	}()
	cmd := exec.Command(s.Real, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		return 99
	}
	return 0
}

// sleepAway sleeps in the shim's own folder: a hanging git that the code under test kills on a
// timeout would otherwise keep the repository folder of the test as its working folder, and on
// Windows a folder that is some process's working folder cannot be removed while that process
// is still being terminated (TerminateProcess is asynchronous). The folder is restored after.
func sleepAway(d time.Duration) {
	if wd, err := os.Getwd(); err == nil {
		if self, err := os.Executable(); err == nil && os.Chdir(filepath.Dir(self)) == nil {
			defer func() { _ = os.Chdir(wd) }() // restoring the directory of a shim that exits right after
		}
	}
	time.Sleep(d)
}

// Install puts the shim first on PATH for the test; the real git stays reachable behind it.
func Install(t *testing.T, rules ...Rule) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	// A second Install in one test would find the first shim as "git" on PATH: the new shim would
	// then run the old one, which runs itself, a chain of processes with no end (the kill of a
	// timeout reaches only the first). The real git is the one the first Install found.
	var prev spec
	if json.Unmarshal([]byte(os.Getenv(env)), &prev) == nil && prev.Real != "" {
		real = prev.Real
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "git"
	if runtime.GOOS == "windows" {
		name = "git.exe"
	}
	dir, err := os.MkdirTemp("", "fakegit")
	if err != nil {
		t.Fatal(err)
	}
	// A shim the code under test killed on a timeout may still hold its file for a moment on Windows
	// (TerminateProcess is asynchronous). The loop below waits, bounded (5 s), for the OS to release
	// that file so the folder can go; it is not synchronisation with the code under test.
	t.Cleanup(func() {
		for range 100 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Logf("fakegit: %s was not removed; shims started: %s", dir, shimReport(dir))
	})
	if err := copyFile(self, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(spec{Real: real, Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(env, string(raw))
	// Under `go test -race` the shim is a race build too, and such a program sleeps a second before it
	// ends (atexit_sleep_ms, https://go.dev/doc/articles/race_detector): a second for each Git call.
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+filepath.Dir(real)+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close() // the copy error is the one returned
		return err
	}
	return out.Close()
}

// shimReport lists the shims that left a PID file in dir and whether each process still exists.
func shimReport(dir string) string {
	// os.ReadDir, not a glob over dir: a temp path may hold glob syntax
	entries, _ := os.ReadDir(dir)
	var files []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "pid-") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	if len(files) == 0 {
		return "none"
	}
	var parts []string
	for _, f := range files {
		pid, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(f), "pid-"))
		if err != nil {
			continue
		}
		state := "gone"
		if p, err := os.FindProcess(pid); err == nil && (runtime.GOOS == "windows" || p.Signal(syscall.Signal(0)) == nil) {
			state = "alive" // on Windows FindProcess fails for a process that no longer exists
		}
		parts = append(parts, fmt.Sprintf("%d %s", pid, state))
	}
	return strings.Join(parts, ", ")
}
