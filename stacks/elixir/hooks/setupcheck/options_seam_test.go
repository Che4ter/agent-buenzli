package setupcheck

import (
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// versionProbe is a probe for a session started in dir with the item options raw; the one place
// the characterization in options_char_test.go meets the options type.
func versionProbe(dir string, raw map[string]any) setup.Probe {
	return setup.Probe{Harness: "claude", Start: dir, Options: model.NewOptions(raw)}
}
