package mixrefresh

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// moveTimeout bounds all that Mix and Mise do in one refresh: they fetch and compile every
// dependency of the project (policy).
const moveTimeout = 20 * time.Minute

const rulesDir = ".claude/rules"

// Mover moves the :buenzli_elixir pin of a Mix project.
type Mover struct {
	timeout time.Duration // of all that Mix and Mise do in one Move; 0 is 20 minutes
}

// Pin implements refresh.Mover.
func (mv Mover) Pin(root, to string) (string, bool, error) {
	p, found, err := readPin(root, to)
	return p.Version, found, err
}

// Move implements refresh.Mover. It runs the project's own Mix, and with it the project's mix.exs, as
// each call of Mix does.
func (mv Mover) Move(ctx context.Context, m refresh.Move, stderr io.Writer) (refresh.Moved, error) {
	p, found, err := readPin(m.Root, m.New)
	if err != nil {
		return refresh.Moved{}, err
	}
	if !found {
		return refresh.Moved{}, errors.New("move the pin: it is gone")
	}
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(mv.timeout, moveTimeout))
	defer cancel()
	moved, err := p.move(ctx, m, stderr)
	var r *refresh.Refused
	if errors.As(err, &r) { // the pin may be in an app, which not every reader knows
		err = refused(p.File, m.New, "%s", r.Reason)
	}
	return moved, err
}

func (p pin) move(ctx context.Context, m refresh.Move, stderr io.Writer) (refresh.Moved, error) {
	before, err := readLock(m.Root, m.New)
	if err != nil {
		return refresh.Moved{}, err
	}
	if _, _, err := entry(m.Root, rulesDir, m.New); err != nil {
		return refresh.Moved{}, err
	}
	for _, written := range []string{"deps", "_build"} {
		if err := noLinks(m.Root, written, m.New); err != nil {
			return refresh.Moved{}, err
		}
	}
	mix, err := findMix(ctx, m)
	if err != nil {
		return refresh.Moved{}, err
	}
	// the file exists, so it keeps its mode
	if err := os.WriteFile(filepath.Join(m.Root, filepath.FromSlash(p.File)), p.replace(m.New), 0o600); err != nil {
		return refresh.Moved{}, fmt.Errorf("move the pin: %w", err)
	}
	// Mix.Tasks.Deps.Update keeps the lock entries of the other dependencies and Mix.Dep.Fetcher
	// fetches the named one; deps.get fetches the rest (lib/mix/tasks/deps.update.ex and
	// lib/mix/dep/fetcher.ex, Elixir 1.20.5).
	if err := mix.task(ctx, stderr, "deps.update", mixscan.Dependency); err != nil {
		return refresh.Moved{}, err
	}
	if err := mix.task(ctx, stderr, "deps.get"); err != nil {
		return refresh.Moved{}, err
	}
	after, err := readLock(m.Root, m.New)
	if err != nil {
		return refresh.Moved{}, err
	}
	if err := compareLocks(before, after, m.New); err != nil {
		return refresh.Moved{}, err
	}
	if err := mix.task(ctx, stderr, "buenzli.rules_sync"); err != nil {
		return refresh.Moved{}, err
	}
	out := refresh.Moved{
		Paths: []string{p.File, mixLock, rulesDir}, // rules_sync always writes glob-table.json there
		Notes: []refresh.Note{{Text: "Rule files changed by hand are rewritten on this branch, and the command cannot name them: read the diff of " + rulesDir}},
	}
	if note, ok := checksNote(ctx, m.Root, p.File); ok {
		out.Notes = append(out.Notes, note)
	}
	out.Changelog, err = fileio.Read(filepath.Join(m.Root, "deps", mixscan.Dependency, "CHANGELOG.md"), fetchrules.MaxChangelog)
	if err != nil {
		out.Notes = append(out.Notes, refresh.Note{Text: "The upgrading sections could not be read", Err: err})
	}
	return out, nil
}
