// Package templates embeds the templates for projects of this folder into the buenzli binary, so
// `buenzli docs template` serves the same bytes to both harnesses from one source. Only the files
// named in the //go:embed lines below are embedded (one per line). Not embedded:
// claude-rules-example.md and rule-file-template.md (templates for rule authors, read in the
// playbook repo, not part of the docs format). agent-file.md is the CLAUDE.md or AGENTS.md that the
// setup item core.agent_file offers.
package templates

import "embed"

// FS holds the docs templates by their file name (no folder).
//
//go:embed adr-template.md
//go:embed agent-file.md
//go:embed arc42-README.md
//go:embed decisions-README.md
//go:embed docs-README.md
//go:embed ideas.md
//go:embed mechanism-register.md
//go:embed product-decisions.md
//go:embed reference-spec.md
var FS embed.FS
