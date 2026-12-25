//go:build !windows

package mixrefresh

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/proctree/proctreetest"
)

// A cancel ends what Mix started, too, and is told as one at each point of the run.
func TestCancelEndsMixAndItsChildren(t *testing.T) {
	const wait = `sleep 60 & echo $! >"$FAKE_PID"; wait`
	for _, tc := range []struct {
		name string
		do   func(*testing.T, repo)
	}{
		{"in a task", func(t *testing.T, _ repo) { t.Setenv("FAKE_DO", `if [ "$1" = deps.get ]; then `+wait+`; fi`) }},
		{"in the look at the trust", func(t *testing.T, r repo) { put(t, filepath.Join(r.bin, "mise"), "#!/bin/sh\n"+wait+"\n", 0o700) }},
		{"in the user's folder, in Mise", func(t *testing.T, r repo) {
			put(t, filepath.Join(r.bin, "mise"), "#!/bin/sh\n[ \"$1\" = trust ] && exit 1\necho $$ >\"$FAKE_PID\"\nexec sleep 60\n", 0o700)
		}},
		{"in the user's folder, in Mix", func(t *testing.T, r repo) {
			put(t, filepath.Join(r.bin, "mix"), "#!/bin/sh\n"+wait+"\n", 0o700)
		}},
		{"in the copy", func(t *testing.T, r repo) {
			put(t, filepath.Join(r.bin, "mix"), "#!/bin/sh\nif [ \"$PWD\" = '"+r.root+"' ]; then echo Mix 1; else "+wait+"; fi\n", 0o700)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, ".", nil)
			marker := filepath.Join(t.TempDir(), "pid")
			t.Setenv("FAKE_PID", marker)
			tc.do(t, r)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go proctreetest.CancelOnMarker(marker, cancel)
			if _, _, err := r.run(t, ctx, r.options()); !errors.Is(err, context.Canceled) {
				t.Errorf("Run = %v, want context.Canceled", err)
			}
			data, err := os.ReadFile(marker)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(3 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Errorf("the child (pid %d) survived the cancel", pid)
					_ = syscall.Kill(pid, syscall.SIGKILL) // it may have ended since
					return
				}
			}
		})
	}
}

func TestUnreadableFolderBelowDepsIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	root := t.TempDir()
	closed := filepath.Join(root, "deps", "closed")
	if err := os.MkdirAll(closed, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	if err := noLinks(root, "deps", newTag); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("noLinks = %v, want fs.ErrPermission", err)
	}
}
