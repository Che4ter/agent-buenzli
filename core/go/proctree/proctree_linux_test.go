package proctree

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// onTerminalEnv marks the test binary that TestSessionHasNoTerminal starts on a terminal.
const onTerminalEnv = "PROCTREE_TEST_ON_TERMINAL"

// TestSessionHasNoTerminal: a child that asks on the terminal fails at once with Session. The test
// runs itself once more as the foreground process of a new terminal.
func TestSessionHasNoTerminal(t *testing.T) {
	if os.Getenv(onTerminalEnv) == "" {
		runOnTerminal(t)
		return
	}
	tty, err := os.Open("/dev/tty")
	if err != nil {
		t.Fatalf("this process has no terminal: %v", err)
	}
	_ = tty.Close() // only opened to see that it can be
	ctx, cancel := context.WithTimeout(t.Context(), deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "read answer </dev/tty")
	cmd.WaitDelay = time.Second
	if err := Run(ctx, cmd, Session); err == nil || ctx.Err() != nil {
		t.Errorf("Run(read from the terminal, Session) = %v with ctx.Err() %v, want the child's own failure", err, ctx.Err())
	}
}

// runOnTerminal runs the calling test in a new process that leads the session of a new terminal.
func runOnTerminal(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "-test.v", "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), onTerminalEnv+"=1")
	cmd.Stdin = newTerminal(t)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true} // Ctty 0: its stdin
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
		t.Errorf("%s on a terminal: %v\n%s", t.Name(), err, out)
	}
}

// newTerminal returns a new pseudoterminal, on which nothing is typed (man 4 pts).
func newTerminal(t *testing.T) *os.File {
	t.Helper()
	open := func(name string) *os.File {
		f, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() }) // nothing is written to it
		return f
	}
	master := open("/dev/ptmx")
	var locked, number int32
	for request, arg := range map[uintptr]*int32{syscall.TIOCSPTLCK: &locked, syscall.TIOCGPTN: &number} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), request, uintptr(unsafe.Pointer(arg))); errno != 0 {
			t.Fatalf("set up a pseudoterminal: %v", errno)
		}
	}
	return open(fmt.Sprintf("/dev/pts/%d", number))
}
