package projconfig

import "slices"

// Written is what a buenzli.toml says as it is written, read without the validation: for a caller
// that has to understand a file fetch-rules would refuse (the hooks, the setup check). A value of the
// wrong type counts as not given, except where a field says so.
type Written struct {
	Repo, Ref string
	// Stacks are the names in `stacks`; HasStacks is whether the key is there at all (absent and empty
	// are two different configs) and StacksRefused whether it is something else than a list of strings.
	Stacks        []string
	HasStacks     bool
	StacksRefused bool
	// HasRepo, HasRef, HasOTPApp and HasElixir are whether the key is there, with whatever value.
	HasRepo, HasRef, HasOTPApp, HasElixir bool
	CoreOff                               bool // `core = false`
	// ElixirFiles are the names of the [[elixir.files]] entries, "" for an entry without one.
	ElixirFiles []string
}

// Lists reports whether `stacks` holds stack.
func (w Written) Lists(stack string) bool { return slices.Contains(w.Stacks, stack) }

// NoStacks reports whether the config says `stacks = []`.
func (w Written) NoStacks() bool { return w.HasStacks && !w.StacksRefused && len(w.Stacks) == 0 }

// Written is the config as it is written; the zero value for an absent file.
func (pc *Parsed) Written() Written {
	if pc == nil {
		return Written{}
	}
	var w Written
	w.Repo, w.HasRepo = text(pc.raw, "repo")
	w.Ref, w.HasRef = text(pc.raw, "ref")
	_, w.HasOTPApp = pc.raw["otp_app"]
	w.CoreOff = pc.raw["core"] == false
	if value, ok := pc.raw["stacks"]; ok {
		list, isList := value.([]any)
		for _, v := range list {
			if s, isString := v.(string); isString {
				w.Stacks = append(w.Stacks, s)
			}
		}
		w.HasStacks, w.StacksRefused = true, !isList || len(w.Stacks) != len(list)
	}
	value, ok := pc.raw["elixir"]
	w.HasElixir = ok
	table, _ := value.(map[string]any)
	files, _ := table["files"].([]any)
	for _, f := range files {
		entry, _ := f.(map[string]any)
		name, _ := entry["name"].(string)
		w.ElixirFiles = append(w.ElixirFiles, name)
	}
	return w
}

// text is the string under key ("" for another type) and whether the key is there.
func text(table map[string]any, key string) (string, bool) {
	v, ok := table[key]
	s, _ := v.(string)
	return s, ok
}
