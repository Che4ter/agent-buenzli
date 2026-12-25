package speccheck

import (
	"fmt"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/globs"
)

// Globs are the path globs of the spec phase: which files are specs, which are plans, and which
// changes a spec commit may carry besides the spec (the SPEC-09 allow-list).
type Globs struct {
	Specs, Plans, GateAllow []string
	NoUI                    bool // `[spec] ui = false`: SPEC-10 (structure and boundaries) in place of SPEC-01, and the bundled rules are the no-ui text
}

// DefaultGlobs are the globs when buenzli.toml or its [spec] table (or one key of it) is absent.
func DefaultGlobs() Globs {
	return Globs{
		Specs:     []string{"docs/**/specs/*.md"},
		Plans:     []string{"docs/**/plans/*.md"},
		GateAllow: []string{"docs/**", "test/fixtures/**", "**/testdata/**"},
	}
}

// LoadGlobs reads the [spec] table of <root>/buenzli.toml through fetchrules.LoadSpec (the one
// validator; no rule config is needed, and a refusal that concerns the rule files does not reach
// it). An absent file or table gives the defaults; an invalid [spec] or an unparsable file is an
// error (the CLI exits 2, the hook logs a skip).
func LoadGlobs(root string) (Globs, error) {
	st, err := fetchrules.LoadSpec(root)
	if fetchrules.IsReadFailure(err) { // a folder, a read failure, a text that is not UTF-8
		return DefaultGlobs(), errkind.New(errkind.Of(err), fmt.Sprintf("%s: cannot be read (%s)", fetchrules.ConfigName, errkind.Of(err)))
	}
	if err != nil {
		return DefaultGlobs(), err
	}
	return GlobsOf(st), nil
}

// GlobsOf is the globs of a validated [spec] table (fetchrules.ParsedConfig.Spec): each key that is
// set replaces its default; a nil table gives the defaults.
func GlobsOf(st *fetchrules.SpecTable) Globs {
	g := DefaultGlobs()
	if st == nil {
		return g
	}
	if st.Specs != nil {
		g.Specs = st.Specs
	}
	if st.Plans != nil {
		g.Plans = st.Plans
	}
	g.NoUI = !st.HasUI()
	if st.GateAllow != nil {
		g.GateAllow = st.GateAllow
	}
	return g
}

// matchAny reports whether rel matches one of the globs.
func (g Globs) matchAny(list []string, rel string) bool {
	for _, glob := range list {
		if globs.Matches(glob, rel) {
			return true
		}
	}
	return false
}

// IsSpec says whether rel is a spec by the globs.
func (g Globs) IsSpec(rel string) bool { return g.matchAny(g.Specs, rel) }

// IsPlan says whether rel is a plan by the globs.
func (g Globs) IsPlan(rel string) bool { return g.matchAny(g.Plans, rel) }

// matchAt reports whether p (relative to the Git toplevel) matches one of the globs, by that path
// and, when p lies inside the project root (rootPrefix, the root's path below the toplevel; "." or
// "" for a root that is the toplevel), by its root-relative path too: a project writes its globs
// relative to the project.
func (g Globs) matchAt(list []string, p, rootPrefix string) bool {
	if g.matchAny(list, p) {
		return true
	}
	if rootPrefix != "." && rootPrefix != "" && strings.HasPrefix(p, rootPrefix+"/") {
		return g.matchAny(list, strings.TrimPrefix(p, rootPrefix+"/"))
	}
	return false
}

// IsSpecAt is IsSpec for a path relative to the Git toplevel (see matchAt).
func (g Globs) IsSpecAt(p, rootPrefix string) bool { return g.matchAt(g.Specs, p, rootPrefix) }

// IsPlanAt is IsPlan for a path relative to the Git toplevel (see matchAt).
func (g Globs) IsPlanAt(p, rootPrefix string) bool { return g.matchAt(g.Plans, p, rootPrefix) }

// IsGateAllowedAt says whether p, relative to the Git toplevel, is on the gate allow-list (see matchAt).
func (g Globs) IsGateAllowedAt(p, rootPrefix string) bool {
	return g.matchAt(g.GateAllow, p, rootPrefix)
}
