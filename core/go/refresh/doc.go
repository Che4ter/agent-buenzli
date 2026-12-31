// Package refresh moves a project's rules to the version of the running binary, on a branch of its
// own: `buenzli refresh`. It names no language; the binary's wiring hands it the stacks' movers.
package refresh

import "github.com/Che4ter/agent-buenzli/core/go/refreshplan"

// Refused is a refresh that the project's state does not allow: the command exits 1 and prints the
// reason and the steps by hand.
type Refused = refreshplan.Refused
