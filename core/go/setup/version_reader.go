package setup

import "github.com/Che4ter/agent-buenzli/core/go/versions"

// The pinned-version readers: for a stack whose buenzli.toml carries no `ref` (the Elixir form; its
// mix.lock pins the version), Options.PinnedVersions says how to read the pin at a root. The docs and spec offers
// read the Git-root config's `ref`, else the reader of a stack the config lists (core/process/rule-delivery.md section 5).

// pinnedVersion is the version the config at root pins: its `ref`, else the first non-empty answer
// of a reader (readers, by stack) of a listed stack. "" when none is known.
func pinnedVersion(readers map[string]func(root string) (string, error), root string, cfg configState) (string, error) {
	if cfg.ref != "" {
		return cfg.ref, nil
	}
	for _, stack := range cfg.stacks {
		f, ok := readers[stack]
		if !ok {
			continue
		}
		v, err := f(root)
		if err != nil {
			return "", err
		}
		if v != "" {
			return v, nil
		}
	}
	return "", nil
}

// offersMinor is the first minor version whose config reader accepts [docs] and the [spec] answer
// keys; a 0.4 reader refuses them (core/process/rule-delivery.md section 5).
var offersMinor = versions.V{Major: 0, Minor: 5}

// pinAllowsOffers reports whether a pinned version is 0.5 or newer (a pre-release counts as its
// minor); a pin that is not a version is unknown and allows nothing.
func pinAllowsOffers(pin string) bool {
	v, err := versions.Parse(pin)
	if err != nil {
		return false
	}
	return v.Major > offersMinor.Major || (v.Major == offersMinor.Major && v.Minor >= offersMinor.Minor)
}
