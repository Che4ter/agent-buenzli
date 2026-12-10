// Package docs detects a project's documentation against the playbook's docs format
// (core/docs-approach/README.md) and prints the inventory the docs-migrate skill starts from
// (`buenzli docs inventory`). It only reads.
package docs

// The current formats are constants compiled into the binary; nothing reads them from the pinned
// ref at run time, so a new format ships with a new binary. DocsFormat is the format of
// core/docs-approach/README.md section 10, SpecFormat the one of core/rules/core-spec.md.
const (
	DocsFormat = 1
	SpecFormat = 1
)
