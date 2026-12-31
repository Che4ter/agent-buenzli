//go:build !windows

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/buildinputs"
)

// The binary's signal context (cmd/buenzli main): a SIGTERM or Ctrl-C cancels the run, which ends
// its git and Credo children through the timeout path; a second signal ends the binary at once.
// These tests build the binary and signal it, so they run on Unix only.

// buildBuenzli builds the binary as <dir>/bin/buenzli (dir a fresh temp folder unless given) with
// the extra go build args, and returns its path.
func buildBuenzli(t *testing.T, dir string, extra ...string) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	if err := buildinputs.Read(filepath.Join("..", "..", "..")); err != nil {
		t.Fatal(err)
	}
	if dir == "" {
		dir = t.TempDir()
	}
	bin := filepath.Join(dir, "bin", "buenzli")
	args := append(append([]string{"build", "-o", bin}, extra...), "../cmd/buenzli")
	if out, err := exec.CommandContext(t.Context(), "go", args...).CombinedOutput(); err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return bin
}

// writeExec writes an executable script.
func writeExec(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// writeFile writes a file and its folders.
func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// hangScript is a fake tool that writes its pid to pidFile (atomically) and then sleeps 30 s in
// the same process (exec), so the pid is the process a kill must reach.
func hangScript(pidFile string) string {
	return "#!/bin/sh\necho $$ > '" + pidFile + ".tmp' && mv '" + pidFile + ".tmp' '" + pidFile + "'\nexec sleep 30\n"
}

// started is one run of the built binary.
type started struct {
	cmd            *exec.Cmd
	stdout, stderr bytes.Buffer
	done           chan struct{} // closed when the binary has ended and been waited for
}

// start runs the binary with args in dir, env as the whole environment and stdin as its input. The
// test context kills it if a test fails before it ends.
func start(t *testing.T, bin, dir string, env []string, stdin string, args ...string) *started {
	t.Helper()
	s := &started{done: make(chan struct{})}
	s.cmd = exec.CommandContext(t.Context(), bin, args...)
	s.cmd.Dir, s.cmd.Env = dir, env
	s.cmd.Stdin = strings.NewReader(stdin)
	s.cmd.Stdout, s.cmd.Stderr = &s.stdout, &s.stderr
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = s.cmd.Wait() // the state is read through ProcessState after done
		close(s.done)
	}()
	t.Cleanup(func() {
		_ = s.cmd.Process.Kill()
		<-s.done
	})
	return s
}

// startGroup is start with the binary as the leader of a new process group, as a harness or a shell
// job starts it; its cleanup kills that whole group. A group signal must go only to such a binary:
// the group of a binary started by start is the group of `go test` itself.
func startGroup(t *testing.T, bin, dir string, env []string, stdin string, args ...string) *started {
	t.Helper()
	s := &started{done: make(chan struct{})}
	s.cmd = exec.CommandContext(t.Context(), bin, args...)
	s.cmd.Dir, s.cmd.Env = dir, env
	s.cmd.Stdin = strings.NewReader(stdin)
	s.cmd.Stdout, s.cmd.Stderr = &s.stdout, &s.stderr
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = s.cmd.Wait() // the state is read through ProcessState after done
		close(s.done)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL) // the group may be gone already
		<-s.done
	})
	return s
}

// signalGroup sends sig to the binary's process group (started by startGroup).
func (s *started) signalGroup(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := syscall.Kill(-s.cmd.Process.Pid, sig); err != nil {
		t.Fatalf("signal group %v: %v", sig, err)
	}
}

// signal sends sig to the binary.
func (s *started) signal(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := s.cmd.Process.Signal(sig); err != nil {
		t.Fatalf("signal %v: %v", sig, err)
	}
}

// endsWithin waits up to d for the binary to end; false when it is still running.
func (s *started) endsWithin(d time.Duration) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(d):
		return false
	}
}

// waitForFile waits up to 20 s for path to exist and returns its trimmed text.
func waitForFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil {
			return strings.TrimSpace(string(b))
		}
		if time.Now().After(deadline) {
			t.Fatalf("waitForFile(%q): not written within 20 s", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// assertGone fails unless the process pid ends within 2 s (kill(pid, 0) answers ESRCH).
func assertGone(t *testing.T, what, pidText string) {
	t.Helper()
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		t.Fatalf("%s pid %q: %v", what, pidText, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL) // leave no orphan behind the failure
			t.Fatalf("%s (pid %d) still exists 2 s after the binary ended (kill 0: %v)", what, pid, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// baseEnv is a closed environment under root: PATH is bin then the system folders, HOME, the state
// and the plugin data folder are temp folders.
func baseEnv(root, bin string) []string {
	return []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + filepath.Join(root, "home"),
		"XDG_STATE_HOME=" + filepath.Join(root, "state"), "CLAUDE_PLUGIN_DATA=" + filepath.Join(root, "data"),
		"LANG=C"}
}

// fetchRulesSetup builds the binary and a project whose fake git writes its pid and hangs on
// `ls-remote` (exec, so the pid is git); it returns the binary, the project, the environment and the
// pid file.
func fetchRulesSetup(t *testing.T) (bin, project string, env []string, pidFile string) {
	t.Helper()
	bin = buildBuenzli(t, "")
	root := t.TempDir()
	project, fake := filepath.Join(root, "project"), filepath.Join(root, "fakebin")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	pidFile = filepath.Join(root, "git.pid")
	writeExec(t, filepath.Join(fake, "git"), "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = ls-remote ]; then\n"+
		"    echo $$ > '"+pidFile+".tmp' && mv '"+pidFile+".tmp' '"+pidFile+"'\n    exec sleep 30\n  fi\ndone\n"+
		"exec '"+realGit+"' \"$@\"\n")
	writeFile(t, filepath.Join(project, "buenzli.toml"), "stacks = []\nrepo = \"https://example.invalid/rules.git\"\nref = \"v1\"\n")
	return bin, project, baseEnv(root, fake), pidFile
}

// fetchRulesInterruptedStderr is the stderr of a `buenzli fetch-rules` whose git ls-remote was cancelled.
const fetchRulesInterruptedStderr = "fetch-rules: git ls-remote was interrupted\n"

// TestSignalStopsChildren: a SIGTERM during `buenzli fetch-rules` ends the hanging git within 2 s
// and answers as the git timeout does (exit 2, the step named on stderr).
func TestSignalStopsChildren(t *testing.T) {
	bin, project, env, pidFile := fetchRulesSetup(t)
	run := start(t, bin, project, env, "", "fetch-rules", "--root", project)
	gitPID := waitForFile(t, pidFile)
	run.signal(t, syscall.SIGTERM)
	if !run.endsWithin(2 * time.Second) {
		t.Fatalf("buenzli fetch-rules: still running 2 s after SIGTERM")
	}
	if got, want := run.cmd.ProcessState.ExitCode(), 2; got != want {
		t.Errorf("buenzli fetch-rules after SIGTERM: exit %d, want %d (stderr %q)", got, want, run.stderr.String())
	}
	if got, want := run.stderr.String(), fetchRulesInterruptedStderr; got != want {
		t.Errorf("buenzli fetch-rules after SIGTERM: stderr %q, want %q", got, want)
	}
	assertGone(t, "the fake git", gitPID)
}

// TestTerminalInterruptReachesGroup: a terminal Ctrl-C sends SIGINT to the whole foreground group,
// so git and the binary get it at once; the binary answers as on SIGTERM (exit 2, the same stderr
// line), never with git's own failure.
func TestTerminalInterruptReachesGroup(t *testing.T) {
	if signal.Ignored(syscall.SIGINT) {
		t.Skip("SIGINT is ignored in this process (a background job of a shell without job control): the fake git inherits that, so a group SIGINT would not reach it")
	}
	bin, project, env, pidFile := fetchRulesSetup(t)
	run := startGroup(t, bin, project, env, "", "fetch-rules", "--root", project)
	gitPID := waitForFile(t, pidFile)
	run.signalGroup(t, syscall.SIGINT)
	if !run.endsWithin(2 * time.Second) {
		t.Fatalf("buenzli fetch-rules: still running 2 s after a group SIGINT")
	}
	if got, want := run.cmd.ProcessState.ExitCode(), 2; got != want {
		t.Errorf("buenzli fetch-rules after a group SIGINT: exit %d, want %d (stderr %q)", got, want, run.stderr.String())
	}
	if got, want := run.stderr.String(), fetchRulesInterruptedStderr; got != want {
		t.Errorf("buenzli fetch-rules after a group SIGINT: stderr %q, want %q", got, want)
	}
	assertGone(t, "the fake git", gitPID)
}

// TestHarnessGroupKillReachesChildren: a harness that kills the hook's process group with SIGKILL
// (no Go code of the binary runs) ends git and a process git started too.
func TestHarnessGroupKillReachesChildren(t *testing.T) {
	bin := buildBuenzli(t, "")
	root := t.TempDir()
	project, fake := filepath.Join(root, "project"), filepath.Join(root, "fakebin")
	gitPID, childPID := filepath.Join(root, "git.pid"), filepath.Join(root, "child.pid")
	writeExec(t, filepath.Join(fake, "git"), "#!/bin/sh\necho $$ > '"+gitPID+".tmp' && mv '"+gitPID+".tmp' '"+gitPID+"'\n"+
		"sleep 60 &\necho $! > '"+childPID+".tmp' && mv '"+childPID+".tmp' '"+childPID+"'\nwait\n")
	writeFile(t, filepath.Join(project, "buenzli.toml"), "stacks = []\nrepo = \"https://example.invalid/rules.git\"\nref = \"v1\"\n")
	run := startGroup(t, bin, project, baseEnv(root, fake), "", "fetch-rules", "--root", project)
	git, child := waitForFile(t, gitPID), waitForFile(t, childPID)
	run.signalGroup(t, syscall.SIGKILL)
	if !run.endsWithin(2 * time.Second) {
		t.Fatalf("buenzli fetch-rules: still running 2 s after a group SIGKILL")
	}
	assertGone(t, "the fake git", git)
	assertGone(t, "the fake git's child", child)
}

// TestSecondSignalExits: a handler that ignores ctx keeps the binary running after the first
// SIGTERM; the second ends it within 1 s (the default action, after the signal context stopped).
func TestSecondSignalExits(t *testing.T) {
	root := t.TempDir()
	plugin := filepath.Join(root, "plugin")
	bin := buildBuenzli(t, plugin, "-tags", "goldentest")
	mark, project := filepath.Join(root, "sleeping"), filepath.Join(root, "project")
	writeFile(t, filepath.Join(project, "README"), "")
	dispatch, err := json.Marshal(map[string]any{"plugin": "agent-buenzli", "hooks": []any{
		map[string]any{"name": "sleep", "call": "test.sleep", "events": []string{"session_start"}, "options": map[string]any{"mark": mark}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(plugin, "hooks", "dispatch.json"), string(dispatch))
	payload := `{"session_id":"s1","cwd":` + strconv.Quote(project) + `,"hook_event_name":"SessionStart","source":"startup"}`
	run := start(t, bin, project, baseEnv(root, filepath.Join(root, "nobin")), payload, "hook", "claude", "session_start")
	waitForFile(t, mark)
	run.signal(t, syscall.SIGTERM)
	if run.endsWithin(300 * time.Millisecond) {
		t.Fatalf("buenzli hook claude session_start ended on the first SIGTERM (state %v); the test.sleep handler ignores ctx, so it must still run", run.cmd.ProcessState)
	}
	run.signal(t, syscall.SIGTERM)
	if !run.endsWithin(1 * time.Second) {
		t.Fatalf("buenzli hook claude session_start: still running 1 s after the second SIGTERM")
	}
	ws, ok := run.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
		t.Errorf("buenzli hook claude session_start after two SIGTERM: state %v, want killed by SIGTERM", run.cmd.ProcessState)
	}
}

// TestHookSignalExitsZero: a SIGTERM while the Credo hook runs a hanging `mix` ends mix within 2 s,
// and the hook answers as its Credo timeout does (exit 0, the same stdout and stderr, a "timeout"
// record in the Credo log).
func TestHookSignalExitsZero(t *testing.T) {
	root := t.TempDir()
	plugin := filepath.Join(root, "plugin")
	bin := buildBuenzli(t, plugin)
	writeFile(t, filepath.Join(plugin, "hooks", "dispatch.json"), `{"plugin": "agent-buenzli", "hooks": [`+
		`{"name": "credo_changed", "call": "elixir.credo_changed", "events": ["post_edit", "post_shell"], "shell": true, "suffixes": [".ex", ".exs"]}]}`)
	project, fake := filepath.Join(root, "project"), filepath.Join(root, "fakebin")
	edited := filepath.Join(project, "lib", "demo_app", "a.ex")
	writeFile(t, filepath.Join(project, "mix.exs"), "")
	writeFile(t, edited, "defmodule DemoApp.A do\nend\n")
	payload := `{"session_id":"s1","cwd":` + strconv.Quote(project) + `,"hook_event_name":"PostToolUse","tool_name":"Write",` +
		`"tool_input":{"file_path":` + strconv.Quote(edited) + `,"content":"defmodule DemoApp.A do\nend\n"},"tool_use_id":"t1"}`
	credoLog := filepath.Join(root, "credo.log")
	env := append(baseEnv(root, fake), "BUENZLI_CREDO_LOG="+credoLog)

	// the reference: the same run ended by its Credo budget
	refPID := filepath.Join(root, "mix-ref.pid")
	writeExec(t, filepath.Join(fake, "mix"), hangScript(refPID))
	ref := start(t, bin, project, append(env, "BUENZLI_CREDO_BUDGET=1"), payload, "hook", "claude", "post_edit")
	if !ref.endsWithin(20 * time.Second) {
		t.Fatalf("buenzli hook claude post_edit with BUENZLI_CREDO_BUDGET=1: still running after 20 s")
	}
	assertGone(t, "the reference run's fake mix", waitForFile(t, refPID))
	if err := os.Remove(credoLog); err != nil {
		t.Fatal(err)
	}

	pidFile := filepath.Join(root, "mix.pid")
	writeExec(t, filepath.Join(fake, "mix"), hangScript(pidFile))
	// a session of its own: the reference run's session was already told "Not checked (time)" for
	// this project, and a session is told that once
	payload = strings.Replace(payload, `"session_id":"s1"`, `"session_id":"s2"`, 1)
	run := start(t, bin, project, env, payload, "hook", "claude", "post_edit")
	mixPID := waitForFile(t, pidFile)
	run.signal(t, syscall.SIGTERM)
	if !run.endsWithin(2 * time.Second) {
		t.Fatalf("buenzli hook claude post_edit: still running 2 s after SIGTERM")
	}
	if got, want := run.cmd.ProcessState.ExitCode(), ref.cmd.ProcessState.ExitCode(); got != 0 || got != want {
		t.Errorf("buenzli hook claude post_edit after SIGTERM: exit %d, want 0 (the timeout run: %d)", got, want)
	}
	if got, want := run.stdout.String(), ref.stdout.String(); got != want {
		t.Errorf("buenzli hook claude post_edit after SIGTERM: stdout %q, want the timeout run's %q", got, want)
	}
	if got, want := run.stderr.String(), ref.stderr.String(); got != want {
		t.Errorf("buenzli hook claude post_edit after SIGTERM: stderr %q, want the timeout run's %q", got, want)
	}
	assertGone(t, "the fake mix", mixPID)
	logText, err := os.ReadFile(credoLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logText), `"outcome":"timeout"`) && !strings.Contains(string(logText), `"outcome": "timeout"`) {
		t.Errorf("buenzli hook claude post_edit after SIGTERM: Credo log %q, want a timeout record", logText)
	}
}

// TestHarnessGroupKillReachesCredo: a harness that kills the hook's process group with SIGKILL ends
// the Credo hook's `mix` and a process it started too.
func TestHarnessGroupKillReachesCredo(t *testing.T) {
	root := t.TempDir()
	plugin := filepath.Join(root, "plugin")
	bin := buildBuenzli(t, plugin)
	writeFile(t, filepath.Join(plugin, "hooks", "dispatch.json"), `{"plugin": "agent-buenzli", "hooks": [`+
		`{"name": "credo_changed", "call": "elixir.credo_changed", "events": ["post_edit", "post_shell"], "shell": true, "suffixes": [".ex", ".exs"]}]}`)
	project, fake := filepath.Join(root, "project"), filepath.Join(root, "fakebin")
	edited := filepath.Join(project, "lib", "demo_app", "a.ex")
	writeFile(t, filepath.Join(project, "mix.exs"), "")
	writeFile(t, edited, "defmodule DemoApp.A do\nend\n")
	payload := `{"session_id":"s1","cwd":` + strconv.Quote(project) + `,"hook_event_name":"PostToolUse","tool_name":"Write",` +
		`"tool_input":{"file_path":` + strconv.Quote(edited) + `,"content":"defmodule DemoApp.A do\nend\n"},"tool_use_id":"t1"}`
	mixPID, childPID := filepath.Join(root, "mix.pid"), filepath.Join(root, "child.pid")
	writeExec(t, filepath.Join(fake, "mix"), "#!/bin/sh\necho $$ > '"+mixPID+".tmp' && mv '"+mixPID+".tmp' '"+mixPID+"'\n"+
		"sleep 60 &\necho $! > '"+childPID+".tmp' && mv '"+childPID+".tmp' '"+childPID+"'\nwait\n")
	run := startGroup(t, bin, project, baseEnv(root, fake), payload, "hook", "claude", "post_edit")
	mix, child := waitForFile(t, mixPID), waitForFile(t, childPID)
	run.signalGroup(t, syscall.SIGKILL)
	if !run.endsWithin(2 * time.Second) {
		t.Fatalf("buenzli hook claude post_edit: still running 2 s after a group SIGKILL")
	}
	assertGone(t, "the fake mix", mix)
	assertGone(t, "the fake mix's child", child)
}
