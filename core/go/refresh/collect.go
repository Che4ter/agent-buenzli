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
	// installRun is a run of an install script with a version written out.
	installRun = regexp.MustCompile(`\binstall\.(?:sh|ps1)\b.*?\s(?:--version|-Version)[ =:]+["']?v?([0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*)`)
)

// ciLines returns the lines of the workflows below top that install a version other than the
// release tag to, each as "<file>: <line>", and notes about what was not read or not shown.
func ciLines(top, to string) (lines, notes []string) {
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
		text := strings.NewReplacer("\\\r\n", " ", "\\\n", " ").Replace(string(data))
		for line := range strings.SplitSeq(text, "\n") {
			line = strings.TrimSpace(line)
			if !installsOther(line, want) {
				continue
			}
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
		notes = append(notes, fmt.Sprintf("%d more CI lines install another version", more))
	}
	if unread {
		notes = append(notes, "Not every workflow in .github/workflows could be read: check the versions CI installs")
	}
	return lines, notes
}

// installsOther reports whether line installs buenzli in a version that is not want, or a setup
// action whose version it does not name.
func installsOther(line, want string) bool {
	if strings.HasPrefix(line, "#") {
		return false
	}
	if m := setupAction.FindStringSubmatch(line); m != nil {
		return cmp.Or(m[1], m[2]) != want // the ref is what runs, whatever the comment says
	}
	line = setup.CutComment(line)
	// other projects have an install.sh too
	if !strings.Contains(line, "buenzli") && !strings.Contains(line, "setup/install.") {
		return false
	}
	m := installRun.FindStringSubmatch(line)
	return m != nil && m[1] != want
}
