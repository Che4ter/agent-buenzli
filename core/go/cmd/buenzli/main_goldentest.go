//go:build goldentest

package main

import (
	"os"
	"strconv"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/dispatch"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
	"github.com/Che4ter/agent-buenzli/core/go/testhooks"
)

// The golden cases' test.* handlers and detectors exist only in the goldentest build.
func init() {
	for name, h := range testhooks.Handlers() {
		dispatch.Register(name, h)
	}
	for name, d := range testhooks.Detectors() {
		stacks.Register(name, d)
	}
	// The goldentest build lets a case shorten the setup check's shared deadline (6 s in the real binary).
	if ms, err := strconv.Atoi(os.Getenv("BUENZLI_SETUP_DEADLINE_MS")); err == nil && ms > 0 {
		setup.Deadline = time.Duration(ms) * time.Millisecond
	}
	for name, d := range testhooks.SetupDetectors() {
		setup.Register(name, d)
	}
}
