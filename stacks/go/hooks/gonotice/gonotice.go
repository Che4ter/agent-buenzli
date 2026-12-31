// Package gonotice words what the Go hooks tell about what they did not check: each cause once per
// agent of a session and module, or per folder or file where the cause is its own (Gaps).
//
// One kind of cause is a run that checked nothing because the module's dependencies cannot be loaded,
// which ClassifyIn recognises. The Go hooks run their tools with GOPROXY=off and never download, so
// after a change to the dependencies (a git pull, a new import) go vet and staticcheck fail to load
// the packages. Unlike code that does not compile yet, the agent cannot see this from its edits; both
// hooks tell it under one key, so it is told once between them.
//
// The other kind leaves single folders or files unchecked. These causes are per hook, so that one
// hook's notice does not silence the other's.
package gonotice

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

// Cause is why something of a module was not checked. It is the message of Key, and for the
// dependency causes also the log reason of the run.
type Cause string

// The causes of a module whose dependencies the go command cannot load, each with its own fix in
// Text.
const (
	// CacheMissing is a dependency that is not in the module cache.
	CacheMissing Cause = "modules_missing"
	// SumMissing is a go.sum or go.mod that lacks entries for the dependencies.
	SumMissing Cause = "go_sum_missing"
	// NotProvided is an imported package that no required module provides, or that the vendor
	// folder lacks.
	NotProvided Cause = "package_not_provided"
)

// The causes that leave package folders or files unchecked, one per hook and reason.
const (
	VetOverCap     Cause = "vet_over_cap"
	VetNoGo        Cause = "vet_no_go"
	VetNoToolchain Cause = "vet_no_toolchain"
	VetFailed      Cause = "vet_failed"
	// VetDependency is a package that go vet did not reach since one that it imports does not
	// build.
	VetDependency     Cause = "vet_dependency"
	VetAnalyzerFailed Cause = "vet_analyzer_failed"
	GofmtMissing      Cause = "gofmt_missing"
	GofmtFailed       Cause = "gofmt_failed"
	GofmtUnreadable   Cause = "gofmt_unreadable"
	// VetExcludedFile and StaticcheckExcludedFile are a changed file that the build on this host
	// leaves out (gotool.LeftOut), in a folder that may hold others.
	VetExcludedFile         Cause = "vet_excluded_file"
	StaticcheckExcludedFile Cause = "staticcheck_excluded_file"
	StaticcheckOverCap      Cause = "staticcheck_over_cap"
	StaticcheckNoGo         Cause = "staticcheck_no_go"
	StaticcheckNoToolchain  Cause = "staticcheck_no_toolchain"
	StaticcheckTooOld       Cause = "staticcheck_too_old"
	StaticcheckFailed       Cause = "staticcheck_failed"
	StaticcheckNoPackage    Cause = "staticcheck_no_package"
	// StaticcheckNoPackageMaybe is a run in which perhaps no package loaded: not
	// StaticcheckNoPackage, so that it does not silence that later.
	StaticcheckNoPackageMaybe Cause = "staticcheck_no_package_maybe"
	// StaticcheckPartial, StaticcheckExcluded and StaticcheckMaybe are what a partial run leaves
	// unchecked: they do not say that no package is known to be loaded, so they have keys of their
	// own.
	StaticcheckPartial  Cause = "staticcheck_partial"
	StaticcheckExcluded Cause = "staticcheck_excluded"
	StaticcheckMaybe    Cause = "staticcheck_maybe_partial"
	// StaticcheckConfig and StaticcheckConfigMaybe are a staticcheck.conf that cannot be read: the
	// folders below it, and those that may import one below it.
	StaticcheckConfig      Cause = "staticcheck_config"
	StaticcheckConfigMaybe Cause = "staticcheck_config_maybe"
)

// why is the reason of a cause that leaves folders or files unchecked, "" for a dependency cause.
func (c Cause) why() string {
	switch c {
	case VetOverCap, StaticcheckOverCap:
		return "output over the cap"
	case VetNoGo, StaticcheckNoGo:
		return "no go binary"
	case VetNoToolchain, StaticcheckNoToolchain:
		return "toolchain not available"
	case StaticcheckTooOld:
		return "it is built with an older Go"
	case VetFailed:
		return "the go command failed"
	case VetDependency:
		return "a package it imports does not build"
	case VetAnalyzerFailed:
		return "an analyzer failed"
	case GofmtMissing:
		return "not in this Go's GOROOT/bin, install it there"
	case GofmtUnreadable:
		return "the file cannot be read or is too large"
	case VetExcludedFile, StaticcheckExcludedFile:
		return "not in this host's build"
	case GofmtFailed, StaticcheckFailed:
		return "it failed"
	case StaticcheckNoPackage:
		return "a package does not load"
	case StaticcheckNoPackageMaybe:
		return "perhaps not loaded: a package does not load"
	case StaticcheckPartial:
		return "does not load, nor do packages that import it"
	case StaticcheckExcluded:
		return "build constraints exclude it; packages that import it are not checked either"
	case StaticcheckMaybe:
		return "perhaps stopped by a package that does not load"
	case StaticcheckConfig:
		return "staticcheck.conf cannot be read"
	case StaticcheckConfigMaybe:
		return "perhaps stopped by a staticcheck.conf that cannot be read"
	}
	return ""
}

// ofPlace reports whether c is something of the named folder or file itself, so that a notice for one
// says nothing about the next. Any other cause (no go, a failed tool) is one of the module and the
// machine.
func (c Cause) ofPlace() bool {
	switch c {
	case VetDependency, VetAnalyzerFailed, GofmtUnreadable, VetExcludedFile, StaticcheckExcludedFile,
		StaticcheckNoPackage, StaticcheckPartial, StaticcheckExcluded:
		return true
	}
	return false
}

// markers are the texts of the go command (and of staticcheck's compile entries, which carry its
// errors), most specific first: with -mod=mod one line holds "cannot find module providing
// package" and "module lookup disabled by GOPROXY=off". Any other load or compile error is no
// cause.
var markers = []struct {
	text  string
	cause Cause
}{
	{"cannot find module providing package", NotProvided},
	{"no required module provides package", NotProvided},
	{"go: inconsistent vendoring", NotProvided},
	{"missing go.sum entry", SumMissing},
	{"go: updates to go.mod needed", SumMissing},
	{"module lookup disabled by GOPROXY=off", CacheMissing},
}

// downloading is the line the go command prints when it starts a module fetch. It is also printed
// when it unpacks a module that is already cached, so it names the cause only together with a
// marker (classify then returns the marker's line) or when no other message is in the text.
const downloading = "go: downloading "

// classify reports why the tool output text names dependencies that cannot be loaded, and returns
// the first line holding the most specific marker found (trimmed). A bare download line counts
// only when it is the whole output (no other message, so no compile error).
func classify(text string) (cause Cause, line string, ok bool) {
	lines := strings.Split(text, "\n")
	for _, m := range markers {
		for _, l := range lines {
			if strings.Contains(l, m.text) {
				return m.cause, strings.TrimSpace(l), true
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
			return "", "", false
		}
	}
	if first == "" {
		return "", "", false
	}
	return CacheMissing, first, true
}

// goModCap bounds the read of go.mod (unit: bytes).
const goModCap = 1 << 20

// ClassifyIn reports why the output text of a tool run in the module at modRoot names
// dependencies that cannot be loaded, and returns the first line holding the most specific marker
// (trimmed). A bare download line counts only when it is the whole output (no other message, so no
// compile error). A line saying that no module
// provides a package of that module itself does not count: the import path is wrong or the
// package is not written yet, which is a compile error.
func ClassifyIn(modRoot, text string) (cause Cause, line string, ok bool) {
	if own := ModulePath(modRoot); own != "" {
		text = dropOwn(text, own)
	}
	return classify(text)
}

// dropOwn is text without the lines that name a package of the module own as provided by no
// module.
func dropOwn(text, own string) string {
	var kept []string
	for _, l := range strings.Split(text, "\n") {
		_, pkg, found := strings.Cut(l, "provides package ")
		if !found {
			_, pkg, found = strings.Cut(l, "providing package ")
		}
		if found && !strings.Contains(l, "go.sum") {
			pkg, _, _ = strings.Cut(pkg, ";")
			pkg, _, _ = strings.Cut(pkg, ":")
			if pkg == own || strings.HasPrefix(pkg, own+"/") {
				continue
			}
		}
		kept = append(kept, l)
	}
	return strings.Join(kept, "\n")
}

// ModulePath is the path of the module line of modRoot's go.mod, "" when it cannot be read.
func ModulePath(modRoot string) string {
	data, err := fileio.Read(filepath.Join(modRoot, "go.mod"), goModCap)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(data), "\n") {
		l, _, _ = strings.Cut(l, "//")
		if f := strings.Fields(l); len(f) == 2 && f[0] == "module" {
			return strings.Trim(f[1], "\"`")
		}
	}
	return ""
}

// Resolve is root with symbolic links resolved, or root as given when that fails, so the hooks
// name one module the same way however each reached its path.
func Resolve(root string) string {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		return r
	}
	return root
}

// Key is the reported-set key of the notice of cause for the module at root (an absolute path,
// resolved through Resolve): line 0 and the cause as message, so no finding of a hook shares it.
func Key(root string, cause Cause) reported.Key {
	return reported.Key{File: Resolve(root), Message: string(cause)}
}

// dependencyText is the line of a module at the place where whose dependencies cannot be loaded.
func dependencyText(where string, cause Cause) string {
	var why string
	switch cause {
	case CacheMissing:
		why = "its dependencies are not in the module cache (the hooks never download). Run go mod download there"
	case SumMissing:
		why = "go.sum or go.mod is missing entries for its dependencies. Run go mod tidy there"
	case NotProvided:
		why = "an imported package is in no required module or is not vendored. Run go get <its import path> there if go.mod does not require it (or fix a wrong import path), and go mod vendor where the module has a vendor folder"
	}
	return fmt.Sprintf("Go checks skipped in the module at %s: %s, then the checks resume.", where, why)
}

// Gaps is the folders or files at paths, of the module at root, as not checked for cause by a check
// run: one gap for each, or one for the module when its dependencies cannot be loaded. The hook that
// asks tells it once per Key, or per folder or file where the cause is its own.
func Gaps(job checkrun.Job, root string, cause Cause, paths ...string) []checkrun.Gap {
	if cause.why() == "" {
		return []checkrun.Gap{{Key: Key(root, cause), Text: dependencyText(job.Where(root), cause)}}
	}
	out := make([]checkrun.Gap, len(paths))
	for i, path := range paths {
		key := Key(root, cause)
		if cause.ofPlace() {
			key = Key(path, cause)
		}
		out[i] = checkrun.Gap{Key: key, Head: job.NotChecked(cause.why()), Text: job.Name(path)}
	}
	return out
}
