// Package sessionreset is the hook core.reported_reset: when an agent loses its earlier messages
// (session start with source clear or compact), what the session was already told and sent is
// forgotten, so findings are reported and rule texts are sent again.
package sessionreset

import (
	"context"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/core/go/sentstate"
)

// Handle clears the reported findings and the sent state of the event's session after clear or
// compact, and does nothing for another source. The two are independent: a failure of one is
// logged and does not stop the other. It never answers anything; an explain run removes nothing.
func Handle(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Source != "clear" && ev.Source != "compact" {
		return model.Decision{}, nil
	}
	if env.Explain.Enabled() {
		env.Explain.Line(2, "decision: would forget what this session was told and sent")
		return model.Decision{}, nil
	}
	if err := reported.Reset(env.DataDir, ev.SessionID, ev.AgentID); err != nil {
		logFailed(ctx, "reported", err)
	}
	if err := sentstate.Reset(env.DataDir, ev.SessionID); err != nil {
		logFailed(ctx, "sentstate", err)
	}
	return model.Decision{}, nil
}

func logFailed(ctx context.Context, hook string, err error) {
	hooklog.Event(ctx, map[string]any{"outcome": "reset_failed", "error": string(errkind.Of(err))}, hook)
}
