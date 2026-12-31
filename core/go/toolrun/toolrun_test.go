package toolrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

// childVariable makes the test binary act as the child of a test instead of running the tests.
const childVariable = "TOOLRUN_TEST_CHILD"

func TestMain(m *testing.M) {
	if mode := os.Getenv(childVariable); mode != "" {
		os.Exit(child(mode))
	}
	gitruntest.LeaveHookRepository()
	os.Exit(m.Run())
}

// child is what the test binary does as a child. Its exit code is 9 when a write failed, so that a
// test sees whether the child could write all it had.
func child(mode string) int {
	var err error
	write := func(w io.Writer, b []byte) {
		if _, e := w.Write(b); e != nil {
			err = e
		}
	}
	code := 0
	name, arg, _ := strings.Cut(mode, ":")
	switch name {
	case "env":
		for _, v := range []string{"TOOLRUN_TEST_PARENT", "PWD"} {
			write(os.Stdout, []byte(v+"="+os.Getenv(v)+"\n"))
		}
	case "echo":
		if _, e := io.Copy(os.Stdout, os.Stdin); e != nil {
			err = e
		}
		dir, e := os.Getwd()
		if e != nil {
			err = e
		}
		write(os.Stderr, []byte(dir+" "+strings.Join(os.Args[1:], " ")))
	case "errflood": // arg bytes to stderr only
		n, e := strconv.Atoi(arg)
		err = e
		write(os.Stderr, bytes.Repeat([]byte("x"), n))
	case "hang": // a whole line and half of one, then nothing
		write(os.Stdout, []byte("whole\nhalf"))
		write(os.Stderr, []byte("said"))
		time.Sleep(time.Minute)
	case "exit":
		code, err = strconv.Atoi(arg)
	case "flood": // arg bytes to each stream, without a newline
		n, e := strconv.Atoi(arg)
		err = e
		block := bytes.Repeat([]byte("x"), 32<<10)
		for _, w := range []io.Writer{os.Stdout, os.Stderr} {
			for left := n; left > 0 && err == nil; left -= len(block) {
				write(w, block[:min(left, len(block))])
			}
		}
	case "lines": // a line over the cap between two short ones; the last has no newline
		n, e := strconv.Atoi(arg)
		err = e
		write(os.Stdout, []byte("first\n"))
		block := bytes.Repeat([]byte("x"), 32<<10)
		for left := n; left > 0 && err == nil; left -= len(block) {
			write(os.Stdout, block[:min(left, len(block))])
		}
		write(os.Stdout, []byte("\nlast"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 9
	}
	return code
}

// self is a Call of the test binary as the child mode.
func self(t *testing.T, mode string) Call {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(childVariable, mode)
	// Built with -race, the child would else sleep a second when it exits.
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
	return Call{Name: exe, MaxOut: 1 << 10, Scope: proctree.Group}
}

// run is Run(c) that must end without an error.
func run(t *testing.T, c Call) Output {
	t.Helper()
	out, err := Run(t.Context(), c)
	if err != nil {
		t.Fatalf("Run = %v, stderr %q", err, out.Stderr)
	}
	return out
}

func TestRunEnvironment(t *testing.T) {
	t.Setenv("TOOLRUN_TEST_PARENT", "own")
	t.Setenv("PWD", "/stale")
	c := self(t, "env")
	c.Dir = t.TempDir()
	pwd := c.Dir
	if runtime.GOOS == "windows" { // no PWD to keep accurate there
		pwd = "/stale"
	}
	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"the process's own", nil, "own"},
		{"given", append(os.Environ(), "TOOLRUN_TEST_PARENT=given"), "given"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c.Env = tc.env
			if got, want := string(run(t, c).Stdout), "TOOLRUN_TEST_PARENT="+tc.want+"\nPWD="+pwd+"\n"; got != want {
				t.Errorf("the child saw %q, want %q", got, want)
			}
		})
	}
}

// TestRunStderrElsewhere: stderr goes into Stdout with Merged, and to the writer of the Call.
func TestRunStderrElsewhere(t *testing.T) {
	c := self(t, "echo")
	c.Dir, c.Args, c.Stdin, c.Merged = t.TempDir(), []string{"said"}, []byte("in "), true
	if out := run(t, c); !strings.HasPrefix(string(out.Stdout), "in ") || !strings.HasSuffix(string(out.Stdout), " said") || len(out.Stderr) != 0 {
		t.Errorf("Run(Merged) = stdout %q, stderr %q, want both in stdout", out.Stdout, out.Stderr)
	}
	var to bytes.Buffer
	c.Merged, c.Stderr = false, &to
	if out := run(t, c); string(out.Stdout) != "in " || len(out.Stderr) != 0 || !strings.HasSuffix(to.String(), " said") {
		t.Errorf("Run(Stderr) = stdout %q, stderr %q, writer %q, want stderr in the writer alone", out.Stdout, out.Stderr, to.String())
	}
}

// TestRunLimit: the Limit ends a run whose ctx lives on.
func TestRunLimit(t *testing.T) {
	c := self(t, "hang")
	c.Limit = 3 * time.Second
	if out, err := Run(t.Context(), c); !errors.Is(err, context.DeadlineExceeded) || out.Code != -1 {
		t.Errorf("Run = code %d, %v, want -1, context.DeadlineExceeded", out.Code, err)
	}
}

func TestRunPassesDirArgsAndStdin(t *testing.T) {
	c := self(t, "echo")
	c.Dir, c.Args, c.Stdin = t.TempDir(), []string{"a b", "$HOME"}, []byte("fn main() {}\n")
	out := run(t, c)
	if string(out.Stdout) != string(c.Stdin) || !strings.HasSuffix(string(out.Stderr), " a b $HOME") || out.Code != 0 || out.StdoutTruncated || out.StderrTruncated {
		t.Errorf("Run = stdout %q, stderr %q, code %d, truncated %v %v", out.Stdout, out.Stderr, out.Code, out.StdoutTruncated, out.StderrTruncated)
	}
	want, err := os.Stat(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	dir := strings.TrimSuffix(string(out.Stderr), " a b $HOME")
	if got, err := os.Stat(dir); err != nil || !os.SameFile(want, got) {
		t.Errorf("the child ran in %q, want %q", dir, c.Dir)
	}
}

func TestRunNonZeroExit(t *testing.T) {
	if out := run(t, self(t, "exit:101")); out.Code != 101 {
		t.Errorf("Code = %d, want 101", out.Code)
	}
}

func TestRunCancelled(t *testing.T) {
	c := self(t, "env")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, err := Run(ctx, c); !errors.Is(err, context.Canceled) || out.Code != -1 {
		t.Errorf("Run = code %d, %v, want -1, context.Canceled", out.Code, err)
	}
}

func TestRunStartError(t *testing.T) {
	c := self(t, "env")
	c.Dir = t.TempDir() + "/missing"
	if out, err := Run(t.Context(), c); err == nil || errors.Is(err, exec.ErrNotFound) || out.Code != -1 {
		t.Errorf("Run = code %d, %v, want -1 and an error other than exec.ErrNotFound", out.Code, err)
	}
}

// TestRunKeepsOutputAtTheEndOfCtx: what the child printed comes back with the ctx error.
func TestRunKeepsOutputAtTheEndOfCtx(t *testing.T) {
	c := self(t, "hang")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	out, err := Run(ctx, c)
	if !errors.Is(err, context.DeadlineExceeded) || out.Code != -1 || string(out.Stdout) != "whole\nhalf" || string(out.Stderr) != "said" {
		t.Errorf("Run = stdout %q, stderr %q, code %d, %v, want the output, -1, context.DeadlineExceeded", out.Stdout, out.Stderr, out.Code, err)
	}
}

// TestRunGivesNoHalfLineAfterCtx: a line the end of ctx cut off is no line.
func TestRunGivesNoHalfLineAfterCtx(t *testing.T) {
	c := self(t, "hang")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var got []string
	c.Line = func(line []byte) {
		got = append(got, string(line))
		cancel()
	}
	if _, err := Run(ctx, c); !errors.Is(err, context.Canceled) || !slices.Equal(got, []string{"whole"}) {
		t.Errorf("Run gave the lines %q, %v, want [whole], context.Canceled", got, err)
	}
}

func TestRunCapOfStderrAlone(t *testing.T) {
	out := run(t, self(t, "errflood:"+strconv.Itoa(256<<10+1)))
	if out.StdoutTruncated || !out.StderrTruncated || len(out.Stderr) != 256<<10 || len(out.Stdout) != 0 {
		t.Errorf("Run kept %d and %d bytes, truncated %v %v, want 0 and %d, false true", len(out.Stdout), len(out.Stderr), out.StdoutTruncated, out.StderrTruncated, 256<<10)
	}
}

func TestRunCapOfStderrFromTheCall(t *testing.T) {
	c := self(t, "errflood:"+strconv.Itoa(256<<10+1))
	c.MaxErr = 256<<10 + 1
	if out := run(t, c); out.StderrTruncated || len(out.Stderr) != 256<<10+1 {
		t.Errorf("Run kept %d bytes of stderr, truncated %v, want %d, false", len(out.Stderr), out.StderrTruncated, c.MaxErr)
	}
}

// TestRunCaps: a child that writes far more than the caps writes all of it and ends, and only the
// caps are kept.
func TestRunCaps(t *testing.T) {
	const flood = 64 << 20
	out := run(t, self(t, "flood:"+strconv.Itoa(flood)))
	if len(out.Stdout) != 1<<10 || len(out.Stderr) != 256<<10 || !out.StdoutTruncated || !out.StderrTruncated || out.Code != 0 {
		t.Errorf("Run kept %d and %d bytes, truncated %v %v, code %d, want %d and %d, true true, 0",
			len(out.Stdout), len(out.Stderr), out.StdoutTruncated, out.StderrTruncated, out.Code, 1<<10, 256<<10)
	}
}

func TestRunCapOfOneStream(t *testing.T) {
	for _, tc := range []struct {
		name string
		n    int
		want bool
	}{
		{"at the cap", 1 << 10, false},
		{"one over", 1<<10 + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if out := run(t, self(t, "flood:"+strconv.Itoa(tc.n))); out.StdoutTruncated != tc.want || out.StderrTruncated || len(out.Stdout) != 1<<10 {
				t.Errorf("Run kept %d bytes, truncated %v %v, want %d, %v false", len(out.Stdout), out.StdoutTruncated, out.StderrTruncated, 1<<10, tc.want)
			}
		})
	}
}

func TestRunLines(t *testing.T) {
	cases := []struct {
		name      string
		long      int
		want      []int // lengths of the lines
		truncated bool
	}{
		{"short", 3, []int{5, 3, 4}, false},
		{"at the cap", 1 << 20, []int{5, 1 << 20, 4}, false},
		{"one over", 1<<20 + 1, []int{5, 4}, true},
		{"far over", 64 << 20, []int{5, 4}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := self(t, "lines:"+strconv.Itoa(tc.long))
			var got []int
			c.Line = func(line []byte) { got = append(got, len(line)) }
			out := run(t, c)
			if !slices.Equal(got, tc.want) || out.StdoutTruncated != tc.truncated || out.StderrTruncated || len(out.Stdout) != 0 || out.Code != 0 {
				t.Errorf("Run gave lines of %v bytes, truncated %v, stdout %d bytes, code %d, want %v, %v, 0, 0",
					got, out.StdoutTruncated, len(out.Stdout), out.Code, tc.want, tc.truncated)
			}
		})
	}
}

// TestLineWriter: lines split across chunks, and the writer holds no more than one line's cap.
func TestLineWriter(t *testing.T) {
	var got []string
	w := &lineWriter{line: func(line []byte) { got = append(got, string(line)) }}
	for _, chunk := range []string{"a", "b\nc", "d", "\n\ne\nf", "g"} {
		if n, err := w.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", chunk, n, err)
		}
	}
	w.end()
	if want := []string{"ab", "cd", "", "e", "fg"}; !slices.Equal(got, want) || w.dropped {
		t.Errorf("lines = %q, dropped %v, want %q", got, w.dropped, want)
	}

	got = nil
	block := bytes.Repeat([]byte("x"), 32<<10)
	for range 2048 { // 64 MiB without a newline
		if _, err := w.Write(block); err != nil {
			t.Fatal(err)
		}
		if len(w.buf) > maxLine {
			t.Fatalf("the writer holds %d bytes, want at most %d", len(w.buf), maxLine)
		}
	}
	if cap(w.buf) > 2*maxLine {
		t.Errorf("the writer's buffer grew to %d bytes, want at most %d", cap(w.buf), 2*maxLine)
	}
	w.end()
	if len(got) != 0 || !w.dropped {
		t.Errorf("an over-long line without a newline gave %d lines, dropped %v", len(got), w.dropped)
	}
}
