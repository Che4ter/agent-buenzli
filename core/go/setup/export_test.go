package setup

// What the external tests of this package use: they import refresh, which imports setup.
var (
	DetectRulesRef     = detectRulesRef
	DetectRulesRefresh = detectRulesRefresh
)

// RootProbe is a probe of a binary of the given version at root, the Git top.
func RootProbe(root, version string) Probe {
	p := probe(root, nil)
	p.binary = version
	return p
}
