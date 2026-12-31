package setup

import "github.com/Che4ter/agent-buenzli/core/go/versions"

// pinnedVersion is the version the config at root pins: its `ref`, else the first non-empty answer
// of the Pinner (by stack) of a listed stack. "" when none is known.
func pinnedVersion(pinners map[string]Pinner, root string, cfg configState) (string, error) {
	if cfg.Ref != "" {
		return cfg.Ref, nil
	}
	for _, stack := range cfg.Stacks {
		pinner, ok := pinners[stack]
		if !ok {
			continue
		}
		v, err := pinner.Pinned(root)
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
	return versions.AtLeastMinor(pin, offersMinor.Major, offersMinor.Minor)
}
