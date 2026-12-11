//go:build goldentest

package main

import (
	"maps"
	"os"
	"strconv"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/cli"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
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

// wireTestHooks adds the golden cases' test.* handlers and detectors to w, which exist only in the
// goldentest build.
func wireTestHooks(w *cli.Wiring) {
	maps.Copy(w.Handlers, testhooks.Handlers())
	maps.Copy(w.StackDetectors, testhooks.Detectors())
	maps.Copy(w.SetupDetectors, testhooks.SetupDetectors())
}
