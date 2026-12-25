package mixrefresh

import (
	"os"
	"strings"
	"testing"
)

// The child leads a session of its own, so it has no terminal to ask on (proctree.Session).
func TestChildHasItsOwnSession(t *testing.T) {
	out, err := mixIn{dir: t.TempDir(), env: os.Environ()}.run(t.Context(), "sh", "-c", "read stat </proc/$$/stat; echo $stat")
	if err != nil {
		t.Fatal(err)
	}
	// "pid (name) state ppid pgrp session ...": man 5 proc_pid_stat
	pid, rest, _ := strings.Cut(out, " (")
	fields := strings.Fields(rest[strings.LastIndex(rest, ")")+1:])
	if len(fields) < 4 || fields[3] != pid {
		t.Errorf("stat of the child = %q, want its pid as its session", out)
	}
}
