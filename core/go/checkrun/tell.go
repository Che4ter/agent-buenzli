package checkrun

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

const (
	// maxShown is how many findings the message lists, and how many names a line in it (count; not
	// measured).
	maxShown = 12
	// maxNames is how many names of one reason, which is told once for all of them, a line has (count;
	// not measured).
	maxNames = 100
	// maxName is the longest path in a message, maxMessage the longest text of a finding (unit:
	// characters; not measured).
	maxName, maxMessage = 200, 500
)

// line is the gaps that share a line of the message.
type line struct {
	head string // "" = one gap, whose text is the line
	gaps []Gap
}

// lines is the gaps by the line they stand in, each gap once, in the order they came.
func lines(gaps []Gap) (out []line) {
	at := map[string]int{}
	seen := map[Gap]bool{}
	for _, g := range gaps {
		if seen[g] {
			continue
		}
		seen[g] = true
		i, known := at[g.Head]
		if !known || g.Head == "" {
			i, out = len(out), append(out, line{head: g.Head})
			at[g.Head] = i
		}
		out[i].gaps = append(out[i].gaps, g)
	}
	return out
}

// first is the text of the line with its first shown names, and how many more there are.
func (l line) first(shown int) string {
	names := make([]string, shown)
	for i := range names {
		names[i] = l.gaps[i].Text
	}
	return l.head + ": " + strings.Join(names, ", ") + more(", ", len(l.gaps)-shown)
}

// more says after a list that n of it are left out; "" for none.
func more(before string, n int) string {
	if n == 0 {
		return ""
	}
	return before + "… and " + strconv.Itoa(n) + " more"
}

// room is what is left of the harness's room for the lines of the message.
type room struct {
	budget model.Budget
	left   int
}

func newRoom(env model.HookEnv) *room {
	if env.Budget.Max == 0 {
		return &room{left: math.MaxInt}
	}
	return &room{budget: env.Budget, left: env.Room + 1} // the last line has no line break
}

// take takes the room of text and its line break; false when there is not enough.
func (r *room) take(text string) bool {
	n := r.budget.Len(text) + 1
	if n > r.left {
		return false
	}
	r.left -= n
	return true
}

// most takes the room of the text of as many of n entries as fit and returns their number and the
// text; 0 and "" when not even one fits.
func (r *room) most(n int, text func(shown int) string) (shown int, taken string) {
	for shown = n; shown > 0; shown-- {
		if t := text(shown); r.take(t) {
			return shown, t
		}
	}
	return 0, ""
}

// line takes the room of as much of l as fits and returns how many of its gaps that tells, and the
// text. The gaps of one key are told together, since no later run names the rest of them.
func (r *room) line(l line) (shown int, text string) {
	if l.head != "" {
		n := min(len(l.gaps), maxShown)
		for n < min(len(l.gaps), maxNames) && l.gaps[n].Key != (reported.Key{}) && l.gaps[n].Key == l.gaps[n-1].Key {
			n++
		}
		return r.most(n, l.first)
	}
	g := l.gaps[0]
	for _, text := range []string{g.Text, g.Short} {
		if text != "" && r.take(text) {
			return 1, text
		}
	}
	return 0, ""
}

// texts takes the room of the lines of gaps, as far as there is, and returns them, the keys they tell
// and how many gaps found none.
func (r *room) texts(gaps []Gap) (texts []string, told []reported.Key, untold int) {
	for _, l := range lines(gaps) {
		shown, text := r.line(l)
		untold += len(l.gaps) - shown
		if shown == 0 {
			continue
		}
		texts = append(texts, text)
		for _, g := range l.gaps[:shown] {
			if g.Key != (reported.Key{}) {
				told = append(told, g.Key)
			}
		}
	}
	return texts, told, untold
}

// tell builds the message of the run from what this agent was not told yet, and records what the
// message holds. The findings stand first in it, then what was not checked. What ran out of time
// takes its room first, at most half of it beside a finding and then what the findings leave, since no
// later run tells it; what else does not fit is told by a later run. The findings told before are only
// counted, before a commit and in the last line, if there is room for it; not when a new finding found
// no room, since the count alone would read as no new one.
func (r *run) tell(ctx context.Context) model.Decision {
	if len(r.found) == 0 && len(r.gaps) == 0 {
		return model.Decision{}
	}
	var keys []reported.Key
	for _, f := range r.found {
		keys = append(keys, f.key)
	}
	for _, g := range r.gaps {
		if g.Key != (reported.Key{}) {
			keys = append(keys, g.Key)
		}
	}
	set := reported.Open(r.env.DataDir, r.ev.SessionID, r.ev.AgentID)
	unseen := map[reported.Key]bool{}
	for _, k := range set.Unseen(ctx, keys) {
		unseen[k] = true
	}
	for i, f := range r.found {
		if f.key.File != "" && r.others[fileio.Real(f.key.File)] != "" {
			r.found[i].others, r.found[i].block = true, false
		}
	}
	var fresh []found
	open := 0
	known := map[reported.Key]bool{}
	for _, f := range r.found {
		switch {
		case known[f.key]:
		case unseen[f.key]:
			fresh = append(fresh, f)
		default:
			open++
		}
		known[f.key] = true
	}
	slices.SortStableFunc(fresh, func(a, b found) int { return cmp.Compare(blockFirst(a), blockFirst(b)) })
	blocking := 0
	for _, f := range fresh {
		if f.block {
			blocking++
		}
	}
	var late, rest []Gap
	for _, g := range r.gaps {
		switch {
		case g.Key != (reported.Key{}) && !unseen[g.Key]:
		case g.Late:
			late = append(late, g)
		default:
			rest = append(rest, g)
		}
	}

	space := newRoom(r.env)
	half := *space
	if len(fresh) > 0 {
		half.left /= 2
	}
	before := half.left
	half.texts(late)
	reserved := before - half.left
	space.left -= reserved
	shown, text := space.most(min(len(fresh), maxShown), func(shown int) string { return r.list(fresh, shown) })
	if least := min(blocking, maxShown); shown < least { // named whatever the room
		shown, text = least, r.list(fresh, least)
		space.left -= space.budget.Len(text) + 1
	}
	space.left += reserved
	untold := len(fresh) - shown                 // what is not in the message for want of room
	lateLines, told, missed := space.texts(late) // again: the findings may have left it more
	untold += missed
	var message []string
	if shown > 0 {
		message = append(message, text)
		for _, f := range fresh[:shown] {
			told = append(told, f.key)
		}
	}
	restLines, once, missed := space.texts(rest)
	told, untold = append(told, once...), untold+missed
	message = append(append(message, restLines...), lateLines...)
	last := ""
	switch {
	case len(fresh) > 0 && shown == 0: // the count of the open ones alone would read as no new one
		last = fmt.Sprintf("%s: %s no room in this message.", r.Tool, have(len(fresh)))
	case open > 0 && r.edits == nil: // after each edit it would only repeat itself
		last = r.stillOpen(open)
	}
	if last != "" && space.take(last) {
		message = append(message, last)
	}
	if shown > 0 {
		if files := r.alsoIn(fresh, shown); files != "" && space.take(files) { // the first line of the message is the list
			message[0] += files
		}
	}
	if untold > 0 {
		r.log(ctx, map[string]any{"outcome": "not_told", "reason": "over the length of a list or the room for the message", "count": untold})
	}
	if len(message) == 0 {
		return model.Decision{}
	}
	set.Record(ctx, told)
	if blocking > 0 {
		return model.Decision{Block: []string{strings.Join(message, "\n")}}
	}
	return model.Decision{Context: []string{strings.Join(message, "\n")}}
}

// blockFirst orders the findings: first what the agent has to repair, last what another agent wrote.
func blockFirst(f found) int {
	switch {
	case f.block:
		return 0
	case f.others:
		return 2
	}
	return 1
}

// othersHeader stands over the findings of tool in files that another agent changed. The queue knows
// files, not lines, so some of them may be this agent's.
func othersHeader(tool string) string {
	return tool + " in files that another agent changed too (repair what is yours, report the rest):"
}

// stillOpen is the line for n findings that the agent was told before.
func (r *run) stillOpen(n int) string {
	if r.StillOpen != nil {
		return r.StillOpen(n)
	}
	return notchecked.StillOpen(r.Tool, n)
}

// have is "1 finding has" or "<n> findings have".
func have(n int) string {
	if n == 1 {
		return "1 finding has"
	}
	return count(n, "finding") + " have"
}

// list is the first shown of the findings, in the order of blockFirst, each kind below its header, and
// how many more there are.
func (r *run) list(fresh []found, shown int) string {
	headers := []string{r.BlockHeader, r.Header, othersHeader(r.Tool)}
	var b strings.Builder
	for i, f := range fresh[:max(shown, 1)] {
		kind := blockFirst(f)
		if i == 0 || kind != blockFirst(fresh[i-1]) {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(headers[kind])
		}
		if i < shown {
			b.WriteString("\n" + f.text)
		}
	}
	b.WriteString(more("\n", len(fresh)-shown))
	return b.String()
}

// alsoIn names the files that only the findings after the first shown are in, "" for none: no later
// run speaks of a file that nobody edits again.
func (r *run) alsoIn(fresh []found, shown int) string {
	files := map[string]bool{"": true} // "" = a finding in no file
	for _, f := range fresh[:shown] {
		files[f.key.File] = true
	}
	var names []string
	for _, f := range fresh[shown:] {
		if !files[f.key.File] {
			files[f.key.File] = true
			names = append(names, r.job.Name(f.key.File))
		}
	}
	if len(names) == 0 {
		return ""
	}
	listed := min(len(names), maxShown)
	return ", also in " + strings.Join(names[:listed], ", ") + more(", ", len(names)-listed)
}
