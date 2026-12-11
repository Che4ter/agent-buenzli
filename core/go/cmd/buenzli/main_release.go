//go:build !goldentest

package main

import (
	"github.com/Che4ter/agent-buenzli/core/go/cli"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// setupOptions are the release binary's setup check options: the defaults.
func setupOptions() setup.Options { return setup.Options{} }

// wireTestHooks adds nothing to the release binary (see main_goldentest.go).
func wireTestHooks(*cli.Wiring) {}
