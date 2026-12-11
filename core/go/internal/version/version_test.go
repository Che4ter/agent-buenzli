package version

import "testing"

// A build without -X answers the dev default (scripts/test/build-binaries-test.sh pins the release
// build: `buenzli version` == VERSION).
func TestDefault(t *testing.T) {
	if got := String(); got != "0.0.0-dev" {
		t.Errorf("String() = %q, want %q", got, "0.0.0-dev")
	}
}
