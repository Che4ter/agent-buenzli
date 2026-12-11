package digest

import "github.com/Che4ter/agent-buenzli/core/go/model"

// digestEnv is a HookEnv with the entry options raw; the one place the characterization in
// options_char_test.go meets the options type.
func digestEnv(raw map[string]any, pluginRoot string, stacks []string) model.HookEnv {
	return model.HookEnv{PluginRoot: pluginRoot, Stacks: stacks, Options: model.NewOptions(raw)}
}
