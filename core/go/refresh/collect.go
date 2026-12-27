package refresh

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// RuleChanges are the rule ids that a refresh adds, rewords and removes.
type RuleChanges struct {
	New, Changed, Gone []string
}

// ruleItems reads the rule lines of the rule files of the project at root, by id.
func ruleItems(root string) (map[string]string, error) {
	dir := filepath.Join(root, ".claude", "rules")
	files, err := fileio.List(dir, ".md")
	if err != nil && !fileio.IsNotExist(err, dir) {
		return nil, err
	}
	items := map[string]string{}
	for _, f := range files {
		data, err := fileio.Read(f, fetchrules.MaxReadBytes)
		if err != nil {
			return nil, err
		}
		for _, l := range ruleids.Parse(string(data)) {
			items[l.ID] += l.Item() + "\n"
		}
	}
	return items, nil
}

func compareRules(before, after map[string]string) RuleChanges {
	var c RuleChanges
	for _, id := range slices.Sorted(maps.Keys(after)) {
		switch old, found := before[id]; {
		case !found:
			c.New = append(c.New, id)
		case old != after[id]:
			c.Changed = append(c.Changed, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(before)) {
		if _, found := after[id]; !found {
			c.Gone = append(c.Gone, id)
		}
	}
	return c
}

// The bounds of what the report quotes from the workflows (policy).
const (
	maxCILines = 20
	maxCIRunes = 200
)

var (
	// setupAction is a use of the setup action, with the version of its release tag, if the ref is
	// one, and the version its comment names.
	setupAction = regexp.MustCompile(`agent-buenzli/setup@(?:v([0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*)|[^\s"'#]+)["']?(?:\s*#\s*v?([0-9][0-9A-Za-z.+-]*))?`)
	// installRun is a run of an install script with a version; group 1 is the version if it is
	// written out.
	installRun = regexp.MustCompile(`\binstall\.(?:sh|ps1)\b.*?\s(?:--version|-Version)(?:[ =:]+["']?v?(` + release + `))?`)
	// playbook is the playbook's repository: owner and name after nothing that makes it a folder.
	playbook = regexp.MustCompile(`(?:^|[\s"'=:]|github\.com/|githubusercontent\.com/|repos/)[A-Za-z0-9-]+/agent-buenzli(?:$|[^\w-])`)
	// namedVersion is a version set under a name, in YAML or a shell; the groups are both.
	namedVersion = regexp.MustCompile(`(?:^|[\s"'])([A-Za-z_][\w-]*)["']?\s*[:=]\s*["']?v?(` + release + `)["']?\s*$`)
	// ownVersion is the name of such a version of buenzli.
	ownVersion = regexp.MustCompile(`(?i)^buenzli[\w-]*version`)
	// anyRelease is a release version anywhere in a line.
	anyRelease = regexp.MustCompile(`(?:^|[^0-9A-Za-z.])v?(` + release + `)`)
	// fileTail is what the name of a file or a platform puts after a version.
	fileTail = regexp.MustCompile(`[.-](?:tar|tgz|zip|gz|xz|exe|sha256|txt|linux|darwin|macos|windows|amd64|arm64|x86_64|aarch64)\b.*$`)
	// says is a line whose value installs nothing, whatever it names.
	says = regexp.MustCompile(`^(?:- )?["']?(?:name|if|id|path|key|restore-keys|working-directory|description)["']?:`)
	// mixTask is a run of a Mix task of the playbook, ownRun one of the binary: both need an
	// installed one.
	mixTask = regexp.MustCompile(`\bmix\s+buenzli[\w.]*`)
	ownRun  = regexp.MustCompile(`(?:^|[\s/"'])buenzli(?:\.exe)?["']?\s+(?:docs|explain|fetch-rules|hook|refresh|rules|setup|spec-check|version)\b`)
	// otherWay is a way to install buenzli that names no repository of the playbook: a script, an
	// action or an image called after it, or its version under a name.
	otherWay = regexp.MustCompile(`(?i)buenzli[\w-]*\.(?:sh|bash|ps1|py)\b|\buses:.*buenzli|\b(?:docker|podman|image:|container:).*buenzli|^(?:- )?["']?[\w-]*buenzli[\w-]*(?:version|tag|ref)["']?\s*[:=]`)
	// expression is an expression of a workflow.
	expression = regexp.MustCompile(`\$\{\{[^}]*\}\}`)
	// usedName is a variable of a shell or an expression of a workflow.
	usedName = regexp.MustCompile(`\$(?:\{\{[^}]*?\b)?\{?(?:env\.|env:)?([A-Za-z_][\w-]*)`)
)

// release is a release version without its v.
const release = `[0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*`

// ciVersion is what a workflow line says about the version of buenzli it installs.
type ciVersion int

const (
	ciNone   ciVersion = iota // it installs no buenzli
	ciSame                    // the wanted version
	ciOther                   // another one
	ciUnread                  // it does not say which, or in a form that is not known here
)

// ciLines returns the lines of the workflows below top that install a version other than the
// release tag to, or do not say which, each as "<file>: <line>", and notes about what was not
// read or not shown. unread says that a workflow was not read.
func ciLines(top, to string) (lines, notes []string, unread bool) {
	want := strings.TrimPrefix(to, "v")
	files, unread := setup.Workflows(top, func(string, error) {})
	more := 0
	for _, path := range files {
		data, err := fileio.Read(path, setup.MaxFileBytes)
		if err != nil {
			unread = true
			continue
		}
		rel, err := filepath.Rel(top, path)
		if err != nil {
			rel = filepath.Base(path)
		}
		for _, line := range linesToEdit(string(data), want) {
			if len(lines) == maxCILines {
				more++
				continue
			}
			if r := []rune(line); len(r) > maxCIRunes {
				line = string(r[:maxCIRunes]) + " ..."
			}
			lines = append(lines, oneLine(filepath.ToSlash(rel))+": "+oneLine(line))
		}
	}
	if more > 0 {
		notes = append(notes, fmt.Sprintf("%d more CI lines install another version, or do not say which", more))
	}
	if unread {
		notes = append(notes, "Not every workflow in .github/workflows could be read: check the versions CI installs")
	}
	return lines, notes, unread
}

// linesToEdit returns the lines of a workflow that install a version other than want or do not say
// which. For a line that takes its version from a name set in the same text that is the line that
// sets it.
func linesToEdit(text, want string) []string {
	lines := strings.Split(strings.NewReplacer("\\\r\n", " ", "\\\n", " ").Replace(text), "\n")
	set := map[string][]int{} // the lines that set a version, by its name
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
		if m := setVersion(lines[i]); m != nil {
			set[m[1]] = append(set[m[1]], i)
		}
	}
	edit := map[int]bool{}
	for i, line := range lines {
		switch readCILine(line, want) {
		case ciOther:
			edit[i] = true
		case ciUnread:
			own, others := usedNames(line)
			named := false
			for _, name := range own {
				for _, at := range set[name] {
					named = true
					if setVersion(lines[at])[2] != want {
						edit[at] = true
					}
				}
			}
			// a name elsewhere in the line may be the version of another tool: it can only say that
			// all is well
			if !named && !slices.ContainsFunc(others, func(name string) bool {
				return slices.ContainsFunc(set[name], func(at int) bool { return setVersion(lines[at])[2] == want })
			}) {
				edit[i] = true
			}
		}
	}
	var out []string
	for _, i := range slices.Sorted(maps.Keys(edit)) {
		out = append(out, lines[i])
	}
	return out
}

// usedNames returns the variables of line: own those in a word that names buenzli or an install
// script, or that follows the script's version option, others the rest.
func usedNames(line string) (own, others []string) {
	line = expression.ReplaceAllStringFunc(line, func(e string) string { return strings.Join(strings.Fields(e), "") })
	value := false // the word before asks for a version, or names one of buenzli
	for _, word := range strings.Fields(line) {
		low := strings.ToLower(word)
		mine := value || strings.Contains(low, "buenzli") || strings.Contains(low, "-version=")
		for _, m := range usedName.FindAllStringSubmatch(word, -1) {
			if mine {
				own = append(own, m[1])
			} else {
				others = append(others, m[1])
			}
		}
		value = low == "--version" || low == "-version" || strings.HasSuffix(low, ":") && strings.Contains(low, "buenzli")
	}
	return own, others
}

// setVersion returns the match of namedVersion in line, a comment left out; nil without one.
func setVersion(line string) []string {
	if strings.HasPrefix(line, "#") {
		return nil
	}
	return namedVersion.FindStringSubmatch(setup.CutComment(line))
}

// readCILine says which version of buenzli line installs. Known are the lines that install none
// (says, mixTask, ownRun); of the others that name buenzli, one with a version is compared, and one that
// fetches or installs it without one is ciUnread, never ciNone.
func readCILine(line, want string) ciVersion {
	if strings.HasPrefix(line, "#") {
		return ciNone
	}
	compare := func(version string) ciVersion {
		switch version {
		case "":
			return ciUnread
		case want:
			return ciSame
		}
		return ciOther
	}
	if m := setupAction.FindStringSubmatch(line); m != nil {
		return compare(cmp.Or(m[1], m[2])) // the ref is what runs, whatever the comment says
	}
	if says.MatchString(line) {
		return ciNone
	}
	if m := setVersion(line); m != nil && ownVersion.MatchString(m[1]) {
		return compare(m[2])
	}
	line = setup.CutComment(line)
	// other projects have an install.sh too
	if strings.Contains(line, "buenzli") || strings.Contains(line, "setup/install.") {
		if m := installRun.FindStringSubmatch(line); m != nil {
			return compare(m[1])
		}
	}
	line = mixTask.ReplaceAllString(line, " ")
	install := playbook.MatchString(line) || otherWay.MatchString(line)
	line = ownRun.ReplaceAllString(line, " ")
	if !install && !strings.Contains(strings.ToLower(line), "buenzli") {
		return ciNone
	}
	found := releases(line)
	switch {
	case found == nil && install:
		return ciUnread
	case found == nil:
		return ciNone
	case slices.ContainsFunc(found, func(v string) bool { return v != want }):
		return ciOther
	}
	return ciSame
}

// releases returns the release versions in line, without what the name of a file puts after them:
// those in the words that name buenzli, and only without one there all others, since a line can
// install another tool too.
func releases(line string) []string {
	var own, all []string
	for _, word := range strings.Fields(line) {
		for _, m := range anyRelease.FindAllStringSubmatch(word, -1) {
			v := fileTail.ReplaceAllString(m[1], "")
			all = append(all, v)
			if strings.Contains(strings.ToLower(word), "buenzli") {
				own = append(own, v)
			}
		}
	}
	if own != nil {
		return own
	}
	return all
}
