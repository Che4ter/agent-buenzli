//go:build unix

package clippycommit

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/fmtchanged"
)

// onPath puts a shell script as the program name first on PATH.
func onPath(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestCommitBudgetEndsChildren: the compilers that cargo started end with it.
func TestCommitBudgetEndsChildren(t *testing.T) {
	root, p, _ := single(t, "lib")
	marker, answer := filepath.Join(t.TempDir(), "child.pid"), filepath.Join(t.TempDir(), "metadata.json")
	if err := os.WriteFile(answer, metadataOf(t, cargoproj.Metadata{Root: root, Packages: []cargoproj.Package{p}}), 0o600); err != nil {
		t.Fatal(err)
	}
	onPath(t, "cargo", "if [ \"$1\" = metadata ]; then exec cat '"+answer+"'; fi\nsleep 60 &\necho $! > '"+marker+"'\nwait\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	child := make(chan int, 1)
	go func() { // ends the budget when the child runs, or after 10 s
		defer cancel()
		child <- waitForPID(marker)
	}()
	got := handleEvent(ctx, t, check(cargoproj.Seams{}), commit(root, "git commit"), model.HookEnv{})
	want(t, "commit", got, "Not checked by cargo clippy (time): app in the project root."+afterTime+"cargo clippy --locked -p app@0.1.0 --lib --bins --tests --examples"+continues)
	pid := <-child
	if pid == 0 {
		t.Fatal("the stub of cargo never ran")
	}
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Error("the child of cargo survived the budget")
}

// waitForPID is the process id written to the file marker, 0 when there is none after 10 s.
func waitForPID(marker string) int {
	for range 500 {
		if raw, err := os.ReadFile(marker); err == nil && strings.HasSuffix(string(raw), "\n") {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				return pid
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return 0
}

// TestCommitSilentWhereFmtTold: what rust.fmt_changed told of the workspace is not told again.
func TestCommitSilentWhereFmtTold(t *testing.T) {
	root, _, s := single(t, "lib")
	onPath(t, "rustfmt", "cat >/dev/null\ncat >&2 <<'E'\n"+noToolchain+"E\nexit 1\n")
	env := model.HookEnv{DataDir: t.TempDir()}
	ev := model.Event{Kind: model.PostEdit, Cwd: root, Root: root, SessionID: "s1",
		Edits: []model.EditedFile{{Path: filepath.Join(root, "src", "lib.rs"), NewTexts: []string{"fn new"}}}}
	d, err := fmtchanged.Handler()(t.Context(), ev, env)
	if line := skipLine(toolchainWhy, toolchainFix); err != nil || len(d.Context) != 1 || d.Context[0] != line {
		t.Fatalf("fmt_changed = %q, %v, want %q", d.Context, err, line)
	}
	s.clippy = failing(noToolchain)
	want(t, "commit", handle(t, s, root, env))
}
