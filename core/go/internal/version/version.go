// Package version holds the buenzli binary's version, the one source every package reads it from.
// Release builds set it at link time through scripts/build-binary (the one file holding the release
// build flags: -X github.com/Che4ter/agent-buenzli/core/go/internal/version.binary=<VERSION>); a dev
// build keeps the default.
package version

// binary is set at link time (-X); never read from a file at run time. Unexported, so no importer
// can change it.
var binary = "0.0.0-dev"

// String is the binary's version.
func String() string { return binary }
