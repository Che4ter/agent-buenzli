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

// setupOptions lets a golden case shorten the setup check's shared deadline (setup.DefaultDeadline
// in the release binary) through BUENZLI_SETUP_DEADLINE_MS, in the goldentest build only.
func setupOptions() setup.Options {
	var o setup.Options
	if ms, err := strconv.Atoi(os.Getenv("BUENZLI_SETUP_DEADLINE_MS")); err == nil && ms > 0 {
		o.Deadline = time.Duration(ms) * time.Millisecond
	}
	return o
}

// wireTestHooks registers the golden cases' test.* handlers and detectors, which exist only in the
// goldentest build.
func wireTestHooks() {
	for name, h := range testhooks.Handlers() {
		dispatch.Register(name, h)
	}
	for name, d := range testhooks.Detectors() {
		stacks.Register(name, d)
	}
	for name, d := range testhooks.SetupDetectors() {
		setup.Register(name, d)
	}
}
