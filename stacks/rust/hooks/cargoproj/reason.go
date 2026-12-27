package cargoproj

import (
	"cmp"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

// Reason says why a check did not happen. The value is also the reason in the hook's log.
type Reason string

// The reasons.
const (
	CargoMissing       Reason = "cargo_missing"
	RustfmtMissing     Reason = "rustfmt_missing"
	ClippyMissing      Reason = "clippy_missing"
	DenyMissing        Reason = "cargo_deny_missing"
	ToolchainMissing   Reason = "toolchain_missing"
	NotAMember         Reason = "not_a_member"
	LockMissing        Reason = "lock_missing"
	LockOutdated       Reason = "lock_outdated"
	NotDownloaded      Reason = "not_downloaded"
	EditionUnknown     Reason = "edition_unknown"
	SyntaxError        Reason = "syntax_error"
	DoesNotCompile     Reason = "does_not_compile"
	DeniedLint         Reason = "denied_lint"
	DependencyNotBuilt Reason = "dependency_not_built"
	GitFailed          Reason = "git_failed"
	Unknown            Reason = "unknown"
)

// maxText is the longest text of outside origin (a path, a name, an error line) that goes into a
// message (unit: characters).
const maxText = 200

// minContext is what the line that says where an error is may always take (unit: characters).
const minContext = 60

// maxEdition is the longest edition that goes into a message (unit: characters).
const maxEdition = 20

var (
	// scriptErrorLine is a line of a build script (cargo::error=...) that cargo passes on.
	scriptErrorLine = regexp.MustCompile(`^error: [^ @]+@[^ ]+: `)
	// indexSearched is the line of a failed version lookup that looked in a registry, which
	// `cargo fetch` can fill; a folder or a Git repository is not one. Cargo 1.80 writes
	// "registry `name`", later releases "name index".
	indexSearched = regexp.MustCompile("(?m)^location searched: (?:(?:crates\\.io|`[^`]*`) index\\b|registry `)")
	// threadNumber is the number of a panic, which is new at every run.
	threadNumber = regexp.MustCompile(`(thread '[^']*') \([0-9]+\)`)
)

// OneLine is s, which may come from a repository or a tool, as part of a message: one line of at
// most limit characters, a cut one ending in "…". Every character that does not print, line breaks
// and terminal escapes among them, becomes a space, and the ends are trimmed.
func OneLine(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, strings.ToValidUTF8(s, "\ufffd")))
	if runes := []rune(s); len(runes) > limit {
		if limit <= 0 {
			return ""
		}
		return string(runes[:limit-1]) + "…"
	}
	return s
}

// Classify is why cargo (or rustup before it) failed, read from its stderr, and the line that says
// so, through OneLine, at most 200 characters. The line is an error with where it is: the " --> "
// line directly below it, else the last "Caused by:" under it. Of several errors it is one that
// says where or is a build script's own (cargo::error=), and of those the first in order, since
// cargo's builds run in parallel. Without an error line it is the first that is no status line and no
// part of a warning. An empty stderr, as of a child that a signal killed, is Unknown
// with an empty line.
//
// The reason is found by matching the text: cargo offers no other channel for it. Matched is only
// what cargo states itself: the unindented lines that start with "error", "note: ",
// "location searched: " or "As a reminder, " (the offline hint of older releases), and the line directly below "Caused by:". A build script's error is not.
// What a child process printed is indented below its heading and so is not either, except the
// output of the compiler's version probe (rustc -vV), which cargo prints unindented.
func Classify(stderr string) (Reason, string) {
	var own strings.Builder // what the reason is matched against
	var errs []cargoError
	first, previous, warning := "", "", false
	for line := range strings.Lines(stderr) {
		line = strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimSpace(line)
		switch {
		case scriptErrorLine.MatchString(line):
			errs = append(errs, cargoError{line: trimmed, script: true})
		case strings.HasPrefix(line, "error"):
			errs = append(errs, cargoError{line: trimmed})
			own.WriteString(line + "\n")
		case strings.HasPrefix(line, "note: "), strings.HasPrefix(line, "location searched: "), strings.HasPrefix(line, "As a reminder, "):
			own.WriteString(line + "\n")
			if !warning {
				first = cmp.Or(first, trimmed)
			}
		case strings.HasPrefix(previous, "error") && strings.HasPrefix(trimmed, "--> "):
			errs[len(errs)-1].arrow = trimmed
		case previous == "Caused by:" && trimmed != "" && len(errs) > 0:
			errs[len(errs)-1].cause = "Caused by: " + trimmed
			own.WriteString(line + "\n")
		case strings.HasPrefix(line, "warning:"):
			warning = true
		case warning && (trimmed == "" || line[0] == ' ' || strings.HasPrefix(line, "help: ")):
		case !isStatus(line):
			first = cmp.Or(first, trimmed)
		}
		previous = line
	}
	return reasonOf(own.String()), OneLine(cmp.Or(errorText(errs), first), maxText)
}

// cargoError is one error of cargo's stderr and what says where it is.
type cargoError struct {
	line, arrow, cause string
	script             bool // a build script's cargo::error=, which is its own cause
}

// errorText is the text of the one error of errs that stands for them all: of those that say where,
// else of all, the smallest; "" without an error.
func errorText(errs []cargoError) string {
	if len(errs) == 0 {
		return ""
	}
	if located := slices.DeleteFunc(slices.Clone(errs), func(e cargoError) bool { return !e.script && e.context() == "" }); len(located) > 0 {
		errs = located
	}
	e := slices.MinFunc(errs, func(a, b cargoError) int {
		return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.context(), b.context()))
	})
	where := OneLine(e.context(), max(minContext, maxText-1-len([]rune(e.line))))
	if where == "" {
		return e.line
	}
	// The error line is cut first, so that where it is stays.
	return OneLine(e.line, maxText-1-len([]rune(where))) + " " + where
}

func (e cargoError) context() string { return cmp.Or(e.arrow, e.cause) }

// isStatus reports whether line is one of cargo's status lines: a verb right-aligned in twelve
// columns, then a space.
func isStatus(line string) bool {
	if len(line) <= 12 || line[0] != ' ' || line[12] != ' ' {
		return false
	}
	verb := strings.TrimLeft(line[:12], " ")
	return verb != "" && verb[0] >= 'A' && verb[0] <= 'Z' && !strings.ContainsRune(verb, ' ')
}

// reasonOf matches text against the known failures; the first that matches wins (the lock file
// texts mention --offline, so they come before the downloads).
func reasonOf(text string) Reason {
	has := func(part string) bool { return strings.Contains(text, part) }
	switch {
	case has("cannot create the lock file"):
		return LockMissing
	// Older releases say "needs to be updated" for a missing lock file too; the fix of
	// LockOutdated serves both.
	case has("cannot update the lock file"), has("needs to be updated but --locked was passed"):
		return LockOutdated
	case has("believes it's in a workspace when it's not"):
		return NotAMember
	// "for the toolchain" and "for the custom toolchain".
	case has("no such command: `clippy`"), has("'cargo-clippy' is not installed for the"):
		return ClippyMissing
	case has("no such command: `deny`"):
		return DenyMissing
	case has("'rustfmt' is not installed for the"):
		return RustfmtMissing
	case has("is not installed"):
		return ToolchainMissing
	// A crate that does not exist reads like one that is not downloaded; `cargo fetch` then says so.
	case has("failed to download"),
		has("you are in the offline mode (--offline)"),
		has("can't check for updates in offline mode (--offline)"),
		// "found": cargo 1.80 to 1.95, when the names differ in "-" and "_".
		(has("no matching package named") || has("no matching package found") || has("failed to select a version for the requirement")) &&
			has("--offline") && indexSearched.MatchString(text):
		return NotDownloaded
	}
	return Unknown
}

// NoticeKey is what a hook offers to reported.Set for "not checked: r" in the workspace folder
// root, so both hooks tell a reason once between them. root is taken with its symbolic links
// resolved, or cleaned when it cannot be (it may be missing or a file). detail is the error line
// for Unknown, the file for SyntaxError, the path of the package's Cargo.toml relative to root for
// NotAMember and EditionUnknown, the package name for DoesNotCompile, DeniedLint and DependencyNotBuilt, the hook
// for GitFailed (each names its own files), else "".
func NoticeKey(root string, r Reason, detail string) reported.Key {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		resolved = filepath.Clean(root)
	}
	message := "not checked: " + string(r)
	if detail = OneLine(threadNumber.ReplaceAllString(detail, "$1"), maxText); detail != "" {
		message += ": " + detail
	}
	return reported.Key{File: resolved, Message: message}
}

// Notice is the line that tells a reason once: where the check was skipped (see Where), why, and
// the fix. detail is as for NoticeKey. It is "" for SyntaxError (see SyntaxNotice) and for
// DoesNotCompile, DeniedLint, DependencyNotBuilt and GitFailed, which are not told in this form.
func Notice(where string, r Reason, detail string) string {
	why, fix := explanation(r, OneLine(detail, maxText))
	if why == "" {
		return ""
	}
	return skipped(where, why, fix)
}

// SyntaxNotice is the Notice of SyntaxError: rustfmt cannot parse file in the edition it was given.
// The key of it has the file alone as its detail.
func SyntaxNotice(where, file, edition string) string {
	return skipped(where, "rustfmt cannot parse "+OneLine(file, maxText)+" as edition "+OneLine(edition, maxEdition),
		"Fix the syntax error, or edition in Cargo.toml")
}

func skipped(where, why, fix string) string {
	return "Rust check skipped in " + OneLine(where, maxText) + ": " + why + ". " + fix + ", then the checks resume."
}

// customToolchain ends the fix of a missing component: rustup adds none to a custom toolchain.
const customToolchain = " (a custom toolchain needs its own)"

// explanation is why the check of reason r did not happen and what to do, without the final
// punctuation.
func explanation(r Reason, detail string) (why, fix string) {
	switch r {
	case CargoMissing:
		return "cargo is not on PATH", "Put cargo on PATH"
	case RustfmtMissing:
		return "rustfmt is not installed", "Run rustup component add rustfmt, or install the system's rustfmt package" + customToolchain
	case ClippyMissing:
		return "Clippy is not installed", "Run rustup component add clippy, or install the system's clippy package" + customToolchain
	case DenyMissing:
		return "cargo-deny is not installed", "Run cargo install --locked cargo-deny, or put its release binary on PATH"
	case ToolchainMissing:
		return "the toolchain rust-toolchain.toml names is not installed (the hooks never download)", "Run rustup toolchain install"
	case NotAMember:
		return detail + " is below a workspace that does not list it", "Add its folder to members or exclude of that workspace"
	case LockMissing:
		return "Cargo.lock is missing", "Run cargo generate-lockfile"
	case LockOutdated:
		return "Cargo.lock does not match the manifests", "Run cargo check and commit Cargo.lock"
	case NotDownloaded:
		return "a dependency is not downloaded (the hooks never download)", "Run cargo fetch and commit Cargo.lock if it changed"
	case EditionUnknown:
		return "the edition could not be read from " + detail, "Fix that file or set edition in it"
	case Unknown:
		return cmp.Or(strings.TrimRight(detail, ".:; "), "the command failed without an error line"),
			"Run the command there to see the whole error"
	case SyntaxError, DoesNotCompile, DeniedLint, DependencyNotBuilt, GitFailed:
	}
	return "", ""
}

// Where names the folder root in a message, seen from base, the project root or else the working
// folder: "the project root", a path below it with "/", else root itself; through OneLine.
func Where(base, root string) string {
	if rel, ok := project.Rel(base, root); ok {
		if rel == "." {
			return "the project root"
		}
		root = rel
	}
	return OneLine(root, maxText)
}
