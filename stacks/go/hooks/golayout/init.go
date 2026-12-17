package golayout

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
)

// initDeadline bounds the folder walk of --init; MaxEntries bounds its entries.
const initDeadline = 5 * time.Second

// safeName reports whether a folder path can be written as is in a plain TOML basic string or a
// comment: letters and digits of any script (raw UTF-8 is valid TOML), a few punctuation marks,
// no glob metacharacters, quotes, backslash, "#" or control bytes. Any other name is only
// reported on stdout, never written.
func safeName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._/+@%~ -", r) {
			return false
		}
	}
	return true
}

// globFolder is the folder a suggested glob covers, by its form: "<dir>/**/*.go" or "<dir>/*.go".
func globFolder(g string) string {
	if g == "/*.go" {
		return "."
	}
	if d, ok := strings.CutSuffix(g, "/**/*.go"); ok {
		return d
	}
	return strings.TrimSuffix(g, "/*.go")
}

// InitPart is the Go contributor of `buenzli fetch-rules --init`. It is present when "go" was
// requested with --stack and a go.mod exists under root. It writes a [code] table for the package
// folders the default Code globs do not reach; folders it cannot judge only get a note.
func InitPart(ctx context.Context, root string, requested []string) (fetchrules.InitPart, bool, error) {
	return initPart(ctx, root, requested, MaxEntries, initDeadline)
}

// initPart is InitPart with the walk bounded by maxEntries entries and deadline.
func initPart(ctx context.Context, root string, requested []string, maxEntries int, deadline time.Duration) (fetchrules.InitPart, bool, error) {
	if !slices.Contains(requested, "go") {
		return fetchrules.InitPart{}, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	l, err := Walk(ctx, root, maxEntries)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fetchrules.InitPart{Stack: "go", Notes: []string{fmt.Sprintf("go: the folder walk took more than %s; [code] not written, add the package folders by hand", deadline)}}, true, nil
	case err != nil:
		return fetchrules.InitPart{}, false, err
	}
	if !l.HasModule {
		return fetchrules.InitPart{}, false, nil
	}
	part := fetchrules.InitPart{Stack: "go"}
	if l.Truncated {
		part.Notes = []string{fmt.Sprintf("go: more than %d entries; [code] not written, add the package folders by hand", maxEntries)}
		return part, true, nil
	}
	s := Suggest(l, Code)
	var globs, unclear []string
	var odd []string // folders whose name cannot be written safely: notes only
	for _, g := range s.Globs {
		if d := globFolder(g); safeName(d) {
			globs = append(globs, g)
		} else {
			odd = append(odd, d+"/")
		}
	}
	for _, u := range s.Unclear {
		if safeName(u) {
			unclear = append(unclear, u)
		} else {
			odd = append(odd, u)
		}
	}
	if len(globs) > 0 {
		quoted := make([]string, len(globs))
		for i, g := range globs {
			quoted[i] = `"` + g + `"`
		}
		var b strings.Builder
		b.WriteString("[code]\ngo = [" + strings.Join(quoted, ", ") + "]\n")
		for _, u := range unclear {
			b.WriteString("# not added (unclear): " + u + "\n")
		}
		part.Body = b.String()
	}
	// the root ("./") is never unclear: /*.go is in Code, so no special glob is needed
	for _, u := range unclear {
		part.Notes = append(part.Notes, fmt.Sprintf("not added (unclear): %s \u2014 add \"%s**/*.go\" to [code] go if it is project code", u, u))
	}
	for _, o := range odd {
		part.Notes = append(part.Notes, fmt.Sprintf("not added (unusual folder name): %q \u2014 add it to [code] go by hand if it is project code", o))
	}
	return part, true, nil
}
