package cargoproj

import (
	"context"
	"os"

	"github.com/Che4ter/agent-buenzli/core/go/proctree"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
)

// A RunFunc runs a Call as Run does.
type RunFunc func(ctx context.Context, c toolrun.Call) (toolrun.Output, error)

// Run is toolrun.Run for a tool of Rust, whose Env and Scope it sets: the process environment with
// rustup's toolchain downloads off and cargo's terminal settings fixed (no colour, no progress bar,
// neither quiet nor verbose, whatever a .cargo/config.toml says), and a process group that ends with
// the child.
func Run(ctx context.Context, c toolrun.Call) (toolrun.Output, error) {
	c.Scope = proctree.Group
	c.Env = append(os.Environ(), // of two entries for one name the child gets the last
		"RUSTUP_AUTO_INSTALL=0",
		"CARGO_TERM_COLOR=never",
		"CARGO_TERM_PROGRESS_WHEN=never",
		"CARGO_TERM_QUIET=false",
		"CARGO_TERM_VERBOSE=false",
	)
	return toolrun.Run(ctx, c)
}
