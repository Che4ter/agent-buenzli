package mixrefresh

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/setupcheck"
)

// moveTimeout bounds all that Mix and Mise do in one refresh: they fetch and compile every
// dependency of the project (policy).
const moveTimeout = 20 * time.Minute

const rulesDir = ".claude/rules"

// Mover moves the :buenzli_elixir pin of a Mix project.
type Mover struct {
	timeout time.Duration // of all that Mix and Mise do in one Move; 0 is 20 minutes
}

// Pin implements refreshplan.Source.
func (mv Mover) Pin(ctx context.Context, files refreshplan.Files, to string) (refreshplan.Pin, bool, error) {
	p, found, err := readPin(ctx, files, to)
	pin := refreshplan.Pin{File: cmp.Or(p.File, mixExs), Version: p.Version, Slow: true}
	if err != nil && !errors.As(err, &pin.Refused) {
		return refreshplan.Pin{}, false, err
	}
	if !found && pin.Refused == nil {
		return refreshplan.Pin{}, false, nil
	}
	lock, _, err := files.Read(ctx, mixLock, setup.MaxFileBytes)
	var other *refreshplan.NotFileError
	if err != nil && !errors.As(err, &other) { // Move refuses a lock file that is a link
		return refreshplan.Pin{}, false, err
	}
	pin.Lock = refreshplan.Lock{File: mixLock, Version: mixscan.LockedTag(lock), Finish: []string{
		"run `mix deps.update " + mixscan.Dependency + "`", elixirlist.ConvertByHand, "run `mix buenzli.rules_sync`", "commit " + pin.File + ", " + mixLock + ", " + projconfig.Name + " and " + rulesDir + "/",
	}}
	return pin, true, nil
}

// Pinned implements setup.Pinner.
func (mv Mover) Pinned(root string) (string, error) { return setupcheck.PinnedVersion(root) }

// Move implements refresh.Mover. It runs the project's own Mix, and with it the project's mix.exs, as
// each call of Mix does.
func (mv Mover) Move(ctx context.Context, m refresh.Move, stderr io.Writer) (refresh.Moved, error) {
	p, found, err := readPin(ctx, refreshplan.Dir(m.Root), m.New)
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
	files := refreshplan.Dir(m.Root)
	before, err := readLock(ctx, files, m.New)
	if err != nil {
		return refresh.Moved{}, err
	}
	if _, _, err := files.List(ctx, rulesDir); err != nil {
		return refresh.Moved{}, unlinked(err, rulesDir, m.New)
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
	after, err := readLock(ctx, files, m.New)
	if err != nil {
		return refresh.Moved{}, err
	}
	if err := compareLocks(before, after, m.New); err != nil {
		return refresh.Moved{}, err
	}
	out := refresh.Moved{
		Paths: []string{p.File, mixLock, rulesDir}, // rules_sync always writes glob-table.json there
		Notes: []refresh.Note{{Text: "Rule files changed by hand are rewritten on this branch, and the command cannot name them: read the diff of " + rulesDir}},
	}
	config, err := projconfig.Read(m.Root)
	if err != nil {
		return refresh.Moved{}, err
	}
	if config != nil && (len(elixirlist.Names(config)) > 0 || elixirlist.NeedsList(m.Old)) {
		report, err := mix.report(ctx, stderr, "buenzli.rules_sync", "--convert")
		if err != nil {
			return refresh.Moved{}, err
		}
		out.Paths = append(out.Paths, projconfig.Name)
		out.Notes = append(out.Notes, converted(report)...)
	}
	if err := mix.task(ctx, stderr, "buenzli.rules_sync"); err != nil {
		return refresh.Moved{}, err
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

// converted is what `mix buenzli.rules_sync --convert` printed, a note for each line from the one that
// names the config on; Mix may print before it that it compiles.
func converted(out string) []refresh.Note {
	var notes []refresh.Note
	for line := range strings.Lines(out) {
		if line = strings.TrimSpace(line); line != "" && (notes != nil || strings.HasPrefix(line, projconfig.Name+": ")) {
			notes = append(notes, refresh.Note{Text: line})
		}
	}
	if notes == nil {
		return []refresh.Note{{Text: projconfig.Name + " has the short form now: read its diff"}}
	}
	return notes
}
