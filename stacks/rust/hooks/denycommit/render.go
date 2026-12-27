package denycommit

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// maxShown is how many errors the message lists (count).
	maxShown = 12
	// header starts the list of errors. The commit touches the dependencies or their rules, but an
	// error may have been there before.
	header = "cargo deny finds these errors in the workspace (some may be older than this commit):"
	// moreLine is the longest line that ends a list cut short.
	moreLine = "\n… and 100000 more"
	// maxFolders is how many workspaces without time the message names, maxMistakes how many errors
	// of a configuration (count): enough to act on, the rest is counted.
	maxFolders, maxMistakes = 5, 3
)

// line is the error e of the workspace folder root in the message.
func (r *run) line(root string, e denyError) string {
	text := "- " + e.text
	if e.through != "" {
		text += ", through " + e.through
	}
	if where := r.where(root); where != "the project root" {
		text += " [" + where + "]"
	}
	return text
}

// mistakesIn is the first mistakes of the configuration file name, each with its line.
func mistakesIn(name string, mistakes []mistake) string {
	var parts []string
	for i, m := range mistakes {
		if i == maxMistakes {
			parts = append(parts, fmt.Sprintf("%d more", len(mistakes)-i))
			break
		}
		parts = append(parts, fmt.Sprintf("%s:%d: %q: %s", name, m.line, m.span, m.text))
	}
	return strings.Join(parts, "; ")
}

// noTime is the line about the workspaces folders that the budget left out.
func noTime(folders []string) string {
	named := strings.Join(folders[:min(len(folders), maxFolders)], ", ")
	if left := len(folders) - maxFolders; left > 0 {
		named += fmt.Sprintf(" and %d more folders", left)
	}
	return notchecked.Line("time", "cargo-deny in "+named+". Run there: "+handCommand)
}

// decision builds the message from what this agent was not told yet, and records what the message
// holds. The lines about what was not checked take their room first; the errors that do not fit are
// told by a later run. Errors told before are only counted.
func (r *run) decision(ctx context.Context) model.Decision {
	var keys []reported.Key
	for _, i := range append(append([]item(nil), r.findings...), r.skipped...) {
		keys = append(keys, i.key)
	}
	set := reported.Open(r.env.DataDir, r.ev.SessionID, r.ev.AgentID)
	fresh := map[reported.Key]bool{}
	for _, k := range set.Unseen(ctx, keys) {
		fresh[k] = true
	}
	b := r.env.Budget
	var rest []string // the lines below the errors
	var told []reported.Key
	take := func(line string) bool {
		if b.Fit(append(rest, line), "\n", r.env.Room) <= len(rest) {
			return false
		}
		rest = append(rest, line)
		return true
	}
	for _, line := range r.late {
		take(line)
	}
	if len(r.unread) > 0 {
		take(noTime(r.unread))
	}
	for _, i := range r.skipped {
		if fresh[i.key] && i.text != "" && take(i.text) {
			told = append(told, i.key)
			delete(fresh, i.key)
		}
	}
	var news []item
	open := 0
	for _, i := range r.findings {
		if fresh[i.key] {
			news = append(news, i)
		} else {
			open++
		}
	}
	if open > 0 {
		take(stillOpen(open))
	}
	room := r.env.Room - b.Len(header)
	if len(rest) > 0 {
		room -= b.Len(strings.Join(rest, "\n")) + 1
	}
	lines := make([]string, min(len(news), maxShown))
	for i := range lines {
		lines[i] = "\n" + news[i].text
	}
	shown := b.Fit(lines, "", room)
	if shown < len(news) {
		shown = b.Fit(lines, "", room-b.Len(moreLine))
	}
	if shown > 0 {
		list := header + strings.Join(lines[:shown], "")
		if left := len(news) - shown; left > 0 {
			list += "\n… and " + strconv.Itoa(left) + " more"
		}
		rest = append([]string{list}, rest...)
		for _, i := range news[:shown] {
			told = append(told, i.key)
		}
	}
	if left := len(news) - shown; left > 0 {
		if shown == 0 {
			take(noRoom(left))
		}
		cargoproj.LogEvent(ctx, hookName, map[string]any{"outcome": "not_told", "reason": "over the length of the list or the room for the message", "count": left})
	}
	if len(rest) == 0 {
		return model.Decision{}
	}
	set.Record(ctx, told)
	return model.Decision{Context: []string{strings.Join(rest, "\n")}}
}

// noRoom is the line for n errors of which the message can hold none.
func noRoom(n int) string {
	text := "cargo deny: 1 error has"
	if n > 1 {
		text = fmt.Sprintf("cargo deny: %d errors have", n)
	}
	return text + " no room in this message. Run there: " + handCommand
}

// stillOpen is the line for n errors that the agent was told before.
func stillOpen(n int) string {
	if n == 1 {
		return "cargo deny: 1 error told before is still open in the workspace."
	}
	return fmt.Sprintf("cargo deny: %d errors told before are still open in the workspace.", n)
}
