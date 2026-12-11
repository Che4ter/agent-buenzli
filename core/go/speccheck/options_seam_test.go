package speccheck

import "github.com/Che4ter/agent-buenzli/core/go/model"

// specEnv is a HookEnv with the entry options raw; the one place the characterization in
// options_char_test.go meets the options type.
func specEnv(raw map[string]any, pluginRoot string) model.HookEnv {
	return model.HookEnv{PluginRoot: pluginRoot, Options: model.NewOptions(raw)}
}
