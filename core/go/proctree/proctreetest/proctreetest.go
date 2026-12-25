package proctreetest

import (
	"context"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// maxMarker bounds a marker file of a fake child, which holds its pid or one word.
const maxMarker = 64

// CancelAfter is t.Context() cancelled 100 ms after the call: a cancel that reaches the binary
// after the child it ran has exited, as a terminal Ctrl-C's may.
func CancelAfter(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	return ctx
}

// CancelOnMarker cancels once the file at marker has content (the fake child is running), polling
// for at most 5 s, then cancels anyway so the test cannot hang.
func CancelOnMarker(marker string, cancel context.CancelFunc) {
	for range 100 {
		if data, err := fileio.Read(marker, maxMarker); err == nil && len(data) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
}

// SkipWhenSIGINTIgnored skips a test whose fake child must end by SIGINT.
func SkipWhenSIGINTIgnored(t *testing.T) {
	t.Helper()
	if signal.Ignored(syscall.SIGINT) {
		t.Skip("SIGINT is ignored in this process (a background job of a shell without job control): the fake child inherits that and cannot end by SIGINT")
	}
}
