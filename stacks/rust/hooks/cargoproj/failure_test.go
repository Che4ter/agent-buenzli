package cargoproj

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
)

func TestFailure(t *testing.T) {
	root := t.TempDir()
	manifest := filepath.Join(root, "crates", "app", "Cargo.toml")
	const stray = "error: current package believes it's in a workspace when it's not:\ncurrent:   /w/app/Cargo.toml\nworkspace: /w/Cargo.toml\n"
	const noLock = "error: cannot create the lock file /w/Cargo.lock because --locked was passed to prevent this\n"
	failed := fmt.Errorf("%w: exit 101", ErrMetadata)
	tests := []struct {
		name, stderr string
		err          error
		want         Reason
		detail       string
	}{
		{"no cargo", "", &exec.Error{Name: "cargo", Err: exec.ErrNotFound}, CargoMissing, ""},
		{"cannot start", "error: not read\n", errors.New("fork: no memory"), Unknown, "fork: no memory"},
		{"metadata: not a member", stray, failed, NotAMember, "crates/app/Cargo.toml"},
		{"metadata: another error", "error: it broke\n", failed, Unknown, "error: it broke"},
		{"a reason without a detail", noLock, nil, LockMissing, ""},
		{"killed by a signal", "", nil, Unknown, ""},
		{"an error of the context is not read as cargo's", noLock, context.Canceled, Unknown, context.Canceled.Error()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, detail := Failure(toolrun.Output{Code: -1, Stderr: []byte(tc.stderr)}, tc.err, root, manifest)
			if got != tc.want || detail != tc.detail {
				t.Errorf("Failure(%q, %v) = %s, %q, want %s, %q", tc.stderr, tc.err, got, detail, tc.want, tc.detail)
			}
		})
	}
}

func TestRelativeTo(t *testing.T) {
	root := t.TempDir()
	other := filepath.Join(t.TempDir(), "x.rs")
	for _, tc := range []struct{ name, path, want string }{
		{"below", filepath.Join(root, "a", "x.rs"), "a/x.rs"},
		{"elsewhere", other, other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RelativeTo(root, tc.path); got != tc.want {
				t.Errorf("RelativeTo(%q, %q) = %q, want %q", root, tc.path, got, tc.want)
			}
		})
	}
}
