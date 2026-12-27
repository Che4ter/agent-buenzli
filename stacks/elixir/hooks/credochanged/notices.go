package credochanged

import (
	"context"
	"errors"
	"slices"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

// notCheckedReason is why a file was not checked, as the reader sees it.
type notCheckedReason string

// The reasons told once per agent of a session per project; the files Credo leaves out of a run
// (unreadError) are told on every edit instead.
const (
	whyTime     notCheckedReason = "time"
	whyFailed   notCheckedReason = "credo failed"
	whyOverCap  notCheckedReason = "output over the cap"
	whyNoReport notCheckedReason = "no credo report"
	whyDeps     notCheckedReason = "dependencies missing, run mix deps.get"
	whyNoMix    notCheckedReason = "mise cannot resolve mix"
	whyBudget   notCheckedReason = "hook time budget"
	whyLookup   notCheckedReason = "change lookup failed"
	whyGit      notCheckedReason = "git failed"
	whyLock     notCheckedReason = "lock unusable"
	whyQueue    notCheckedReason = "queue not writable"
)

// runReason is the reason of a run error that runCredoCapped has logged.
func runReason(err error) (why notCheckedReason, ok bool) {
	switch {
	case errors.Is(err, errDepsMissing):
		return whyDeps, true
	case errors.Is(err, errFailed):
		return whyFailed, true
	case errors.Is(err, errOverCap):
		return whyOverCap, true
	case errors.Is(err, errNoReport):
		return whyNoReport, true
	}
	return "", false
}

// missed collects the files one call did not check, per project and reason. The zero value is
// empty.
type missed struct {
	keys  []reported.Key
	files map[reported.Key][]string
}

// add records the file rel of the project at root as not checked for why.
func (m *missed) add(root string, why notCheckedReason, rel string) {
	k := reported.Key{File: root, Message: string(why)} // line 0 of a folder: no finding has this key
	if slices.Contains(m.files[k], rel) {
		return
	}
	if m.files == nil {
		m.files = map[reported.Key][]string{}
	}
	m.keys = append(m.keys, k) // repeats are fine: Set.Unseen returns each key once
	m.files[k] = append(m.files[k], rel)
}

// merge adds every file of other to m.
func (m *missed) merge(other missed) {
	for _, k := range other.keys {
		for _, rel := range other.files[k] {
			m.add(k.File, notCheckedReason(k.Message), rel)
		}
	}
}

// append adds to d's context one line per project and reason that set was not told before and
// that fits into what the findings left of the room. It returns the keys of the lines added.
func (m *missed) append(ctx context.Context, env model.HookEnv, set *reported.Set, room *roomLeft, d *model.Decision) []reported.Key {
	var added []reported.Key
	for _, k := range set.Unseen(ctx, m.keys) {
		line, ok := notchecked.Append(model.HookEnv{Budget: env.Budget, Room: room.left(env.Budget)}, "", k.Message, m.files[k])
		if !ok {
			continue
		}
		room.spend(env.Budget, line)
		d.Context = append(d.Context, line)
		added = append(added, k)
	}
	return added
}

// retries are the drained files of one call whose change lookup failed, per project root. They
// stay out of the queue until the call ends, so that no later drain of the call tries them again.
type retries map[string][]string

// flush queues the files again and forgets them.
func (r retries) flush(ctx context.Context, c callShared) {
	for root, paths := range r {
		_, queue := statePaths(root)
		requeue(ctx, c, root, queue, paths, "change lookup failed")
		delete(r, root)
	}
}
