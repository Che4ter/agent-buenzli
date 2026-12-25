package cargoproj

import (
	"context"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
)

// Seams is what a run of a Rust hook takes from outside and a test replaces. The zero value is the
// binary's.
type Seams struct {
	Run   RunFunc          // nil = Run
	Clock func() time.Time // nil = time.Now
}

// Now is the time of s.
func (s Seams) Now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	return time.Now() // TIME-01: deadlines and elapsed times of a process run are wall-clock durations
}

// Runner is what starts the processes of a run of s.
func (s Seams) Runner() RunFunc {
	if s.Run != nil {
		return s.Run
	}
	return Run
}

// LogEvent appends rec to the file that LogVariable names, as a line of the hook named hook.
func LogEvent(ctx context.Context, hook string, rec map[string]any) {
	hooklog.EventTo(ctx, LogVariable, rec, hook)
}
