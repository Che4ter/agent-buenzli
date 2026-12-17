// Package modcache recognises a Go tool run that checked nothing because the module's
// dependencies are not in the module cache, and words the one notice the Go hooks give for it.
//
// The Go hooks run their tools with GOPROXY=off and never download, so after a change that raised
// a dependency (a git pull, before the first build) go vet and staticcheck fail to load the
// packages. Unlike code that does not compile yet, the agent cannot see this from its edits; the
// hooks tell it once per agent of a session per module, under the shared key Key, so vet_changed
// and staticcheck_commit tell it once between them.
package modcache

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

// Reason is the log reason, and the message of Key, of a run that found the module's dependencies
// missing from the module cache.
const Reason = "modules_missing"

// markers are the texts of the go command (and of staticcheck's compile entries, which carry its
// errors) that name a module it would have to download, most specific first. Any other load or
// compile error is not this cause.
var markers = []string{
	"module lookup disabled by GOPROXY=off",
	"missing go.sum entry for module providing package",
	"cannot find module providing package",
}

// downloading is the line the go command prints when it starts a module fetch. It is also printed
// when it unpacks a module that is already cached, so it names the cause only together with a
// marker (Missing then returns the marker's line) or when no other message is in the text.
const downloading = "go: downloading "

// Missing reports whether the tool output text names dependencies missing from the module cache,
// and returns the first line holding the most specific marker found (trimmed). A bare download
// line counts only when it is the whole output (no other message, so no compile error).
func Missing(text string) (line string, ok bool) {
	lines := strings.Split(text, "\n")
	for _, m := range markers {
		for _, l := range lines {
			if strings.Contains(l, m) {
				return strings.TrimSpace(l), true
			}
		}
	}
	var first string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		switch {
		case l == "":
		case strings.HasPrefix(l, downloading):
			if first == "" {
				first = l
			}
		default:
			return "", false
		}
	}
	return first, first != ""
}

// Resolve is root with symbolic links resolved, or root as given when that fails, so the hooks
// name one module the same way however each reached its path.
func Resolve(root string) string {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		return r
	}
	return root
}

// Key is the reported-set key of the notice for the module at root (an absolute path, resolved
// through Resolve): line 0 and the message Reason, so no finding of a hook shares it.
func Key(root string) reported.Key {
	return reported.Key{File: Resolve(root), Message: Reason}
}

// IsNotice reports whether k is a notice key made by Key.
func IsNotice(k reported.Key) bool {
	return k.Line == 0 && k.Message == Reason
}

// Notice is the one-line message for the module at rel, the module root relative to the project
// root ("." for the project root itself).
func Notice(rel string) string {
	where := "the module at " + rel
	if rel == "." || rel == "" {
		where = "the module at the project root"
	}
	return fmt.Sprintf("Go checks skipped in %s: its dependencies are not in the module cache (the hooks never download). Run go mod download there, then the checks resume.", where)
}
