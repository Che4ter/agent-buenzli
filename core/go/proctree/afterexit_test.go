package proctree

import (
	"context"
	"testing"
	"time"
)

// live is t.Context(): no cancel comes.
func live(t *testing.T) context.Context { return t.Context() }

// cancelledAfter100ms is t.Context() cancelled 100 ms from now.
func cancelledAfter100ms(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	time.AfterFunc(100*time.Millisecond, cancel)
	return ctx
}
