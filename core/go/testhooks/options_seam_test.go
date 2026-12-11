//go:build goldentest

package testhooks

import (
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// The one place the characterization in options_char_test.go meets the options type.

func testEnv(raw map[string]any) model.HookEnv { return model.HookEnv{Options: model.NewOptions(raw)} }

func repeatedText(raw map[string]any) (string, bool) { return repeated(testEnv(raw)) }

func testProbe(raw map[string]any) setup.Probe {
	return setup.Probe{Harness: "claude", Options: model.NewOptions(raw)}
}
