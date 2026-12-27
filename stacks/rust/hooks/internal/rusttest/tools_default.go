//go:build !rusttools

package rusttest

import "testing"

// MissingTool skips the test: the default build also runs where the Rust tools are not installed.
func MissingTool(t *testing.T, tool string, err error) {
	t.Helper()
	t.Skipf("needs %s: %v", tool, err)
}

// checkPin accepts any version: only the tagged run holds the tools to the pin.
func checkPin(*testing.T, []string) {}
