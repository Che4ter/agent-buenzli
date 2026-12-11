package errkind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

type kinded struct{}

func (kinded) Error() string { return "kinded" }
func (kinded) Kind() Kind    { return Decode }

func TestOf(t *testing.T) {
	_, statErr := os.Stat(filepath.Join(t.TempDir(), "absent"))
	var syntaxErr error = json.Unmarshal([]byte("{"), new(any))
	var typeErr error = json.Unmarshal([]byte(`"x"`), new(int))
	_, dirErr := os.ReadFile(t.TempDir())
	for _, c := range []struct {
		name string
		err  error
		want Kind
	}{
		{"nil", nil, ""},
		{"own kind", kinded{}, Decode},
		{"own kind wrapped", fmt.Errorf("step: %w", kinded{}), Decode},
		{"New", New(TooLarge, "over the cap"), TooLarge},
		{"deadline", context.DeadlineExceeded, Timeout},
		{"canceled", fmt.Errorf("git: %w", context.Canceled), Timeout},
		{"os deadline", os.ErrDeadlineExceeded, Timeout},
		{"too large", &fileio.TooLargeError{Path: "x", Limit: 1}, TooLarge},
		{"not regular", fmt.Errorf("x: %w", fileio.ErrNotRegular), NotRegular},
		{"a folder", dirErr, NotRegular},
		{"absent file", statErr, NotFound},
		{"absent program", exec.ErrNotFound, NotFound},
		{"permission", &fs.PathError{Op: "open", Path: "x", Err: syscall.EACCES}, Permission},
		{"json syntax", syntaxErr, Decode},
		{"json type", typeErr, Decode},
		{"truncated", fmt.Errorf("decode: %w", io.ErrUnexpectedEOF), Decode},
		{"other os call", &fs.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}, IO},
		{"errno", syscall.EIO, IO},
		{"plain", errors.New("boom"), Other},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Of(c.err); got != c.want {
				t.Errorf("%s: Of(%v) = %q, want %q", c.name, c.err, got, c.want)
			}
		})
	}
}

func TestNewKeepsItsText(t *testing.T) {
	if err := New(Decode, "not UTF-8"); err.Error() != "not UTF-8" {
		t.Errorf("got %q", err.Error())
	}
}
