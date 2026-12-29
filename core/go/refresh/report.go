package refresh

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/versions"
)

// oneLine returns s, a value that comes from the project, as it is when it prints on one line, and
// quoted and escaped when it does not.
func oneLine(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return s
	}
	return strconv.Quote(s)
}

// commitMessage is the message of the refresh commit: what moved, then what the mover noted, without
// the errors.
func commitMessage(old, new string, notes []Note) string {
	message := fmt.Sprintf("Refresh the agent-buenzli rules from %s to %s", old, new)
	if len(notes) == 0 {
		return message
	}
	message += "\n"
	for _, n := range notes {
		message += "\n- " + oneLine(n.Text)
	}
	return message
}

// writeReport tells the user what a successful Run did.
func writeReport(w io.Writer, r Result) {
	if r.Branch == "" {
		fmt.Fprintf(w, "Nothing to do: the pin is at %s already.\n", oneLine(r.Old))
		return
	}
	fmt.Fprintf(w, "Refreshed the agent-buenzli rules from %s to %s.\nBranch: %s\n", oneLine(r.Old), r.New, r.Branch)
	if on := oneLine(r.BaseBranch); on == "" {
		fmt.Fprintf(w, "Base: %s (detached)\n", r.Base)
	} else {
		fmt.Fprintf(w, "Base: %s (%s)\nThe new branch starts from %[2]s and holds its commits: merge it into %[2]s, or into another branch once %[2]s is merged there.\n", r.Base, on)
	}
	fmt.Fprintln(w, "\nChanged files:")
	for _, f := range r.Files {
		fmt.Fprintln(w, "  "+oneLine(f))
	}
	writeRuleIDs(w, r.Rules)
	writeReplaced(w, r.Replaced)
	writeNotes(w, r)
	writeCI(w, r)
	writeUpgrading(w, r)
	if !r.Auto && versions.AtLeastMinor(r.New, 0, 8) {
		fmt.Fprintf(w, "\nWith auto = true under [refresh] in %s a later refresh needs no question first; the merge stays yours.\n"+
			"Set it only once every place that runs `buenzli` for this project, CI included, has 0.8.0 or later.\n", fetchrules.ConfigName)
	}
	fmt.Fprintf(w, "\nNext: read the diff with `git diff HEAD...%s`, run the project's checks on that branch, then merge it.\n", r.Branch)
}

// writeCI lists the workflow lines that install another version or do not say which. With none and every
// workflow read, a project that pins by
// `ref`, and so installs the binary itself, hears where the refresh looked.
func writeCI(w io.Writer, r Result) {
	switch {
	case len(r.CI) > 0:
		fmt.Fprintln(w, "\nCI lines that install another version, or do not say which (not edited; correct them before you merge, with any checksum beside them):")
		for _, l := range r.CI {
			fmt.Fprintln(w, "  "+l)
		}
	case r.ByRef && !r.CIUnread:
		fmt.Fprintln(w, "\nCI: no line found that installs another version; only .github/workflows was read.")
	}
}

func writeUpgrading(w io.Writer, r Result) {
	// Run accepted both: Old is the pin it read, New the target
	from, fromErr := versions.Parse(r.Old)
	to, toErr := versions.Parse(r.New)
	if fromErr != nil || toErr != nil {
		return
	}
	sections := upgrading(r.Changelog, from, to)
	if len(sections) == 0 {
		return
	}
	fmt.Fprintln(w, "\nUpgrading, from the playbook's CHANGELOG.md:")
	for _, s := range sections {
		fmt.Fprintf(w, "\n%s\n", s)
	}
}

func writeRuleIDs(w io.Writer, c RuleChanges) {
	if len(c.New)+len(c.Changed)+len(c.Gone) == 0 {
		return
	}
	fmt.Fprintln(w, "\nRules:")
	for _, g := range []struct {
		name string
		ids  []string
	}{{"new", c.New}, {"changed", c.Changed}, {"gone", c.Gone}} {
		if len(g.ids) > 0 {
			fmt.Fprintf(w, "  %s: %s\n", g.name, strings.Join(g.ids, ", "))
		}
	}
}

// writeReplaced lists the rules whose own replacements in the project may have lost their reason.
func writeReplaced(w io.Writer, replaced []Replaced) {
	if len(replaced) == 0 {
		return
	}
	fmt.Fprintln(w, "\nOwn rules that replace a rule of the playbook (look whether the reason for each still holds):")
	for _, r := range replaced {
		fmt.Fprintf(w, "  %s (%s): %s\n", oneLine(r.ID), r.Now, oneLine(strings.Join(r.By, ", ")))
	}
}

func writeNotes(w io.Writer, r Result) {
	fmt.Fprintln(w, "\nNotes:")
	for _, n := range r.Notes {
		fmt.Fprintln(w, "- "+oneLine(n))
	}
	if len(r.Dirty) > 0 {
		files := make([]string, len(r.Dirty))
		for i, f := range r.Dirty {
			files[i] = oneLine(f)
		}
		fmt.Fprintf(w, "- Uncommitted changes here are not in the branch and can conflict at the merge: %s\n", strings.Join(files, ", "))
	}
	if r.DirtyConfig != "" {
		fmt.Fprintf(w, "- The rules on the branch were written without your uncommitted changes to %s.\n", oneLine(r.DirtyConfig))
	}
	fmt.Fprintln(w, "- The project's Git hooks did not run for the commit.")
}
