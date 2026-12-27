// Package gonotice words the notices the Go hooks give for what they did not check, each told
// once per agent of a session per module and cause (Key), or per folder or file where the cause is
// its own. One kind of cause is a Go tool run
// that checked nothing because the module's dependencies cannot be loaded, which it also
// recognises (ClassifyIn). The other leaves single folders unchecked: output over the cap, a run
// out of time or failed, a missing go or toolchain, a package that does not load, a folder whose
// Go files build constraints all exclude, a staticcheck.conf that cannot be read, a list of changed
// files or a module lock or queue that cannot be used (Unchecked). A git that cannot compare a file
// with HEAD leaves that file unchecked. These are per hook, so that one
// hook's notice does not silence the other's.
//
// The Go hooks run their tools with GOPROXY=off and never download, so after a change to the
// dependencies (a git pull, a new import) go vet and staticcheck fail to load the packages.
// Unlike code that does not compile yet, the agent cannot see this from its edits; the hooks
// tell it once per agent of a session per module and cause, under the shared key Key, so
// vet_changed and staticcheck_commit tell it once between them.
package gonotice

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/notchecked"
	"github.com/Che4ter/agent-buenzli/core/go/reported"
	"github.com/Che4ter/agent-buenzli/stacks/go/hooks/gotool"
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

// The causes that leave package folders unchecked, one per hook and reason.
const (
	VetOverCap      Cause = "vet_over_cap"
	VetTimeout      Cause = "vet_timeout"
	VetNoGo         Cause = "vet_no_go"
	VetNoToolchain  Cause = "vet_no_toolchain"
	VetFailed       Cause = "vet_failed"
	VetLockUnusable Cause = "vet_lock_unusable"
	VetQueueFailed  Cause = "vet_queue_failed"
	VetGitFailed    Cause = "vet_git_failed" // names files
	// VetDependency is a package that go vet did not reach since one that it imports does not
	// build.
	VetDependency Cause = "vet_dependency"
	// VetAnalyzerFailed names the folder with the analyzers (AddPart).
	VetAnalyzerFailed Cause = "vet_analyzer_failed"
	VetNoGofmt        Cause = "vet_no_gofmt" // names files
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
	StaticcheckListTimeout    Cause = "staticcheck_list_timeout"
	StaticcheckListFailed     Cause = "staticcheck_list_failed"
	StaticcheckGitFailed      Cause = "staticcheck_git_failed" // names files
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

// why is the reason of a cause that leaves folders unchecked, "" for a dependency cause.
func (c Cause) why() string {
	switch c {
	case VetOverCap, StaticcheckOverCap:
		return "output over the cap"
	case VetTimeout, StaticcheckListTimeout:
		return "time"
	case VetNoGo, StaticcheckNoGo:
		return "no go binary"
	case VetNoToolchain, StaticcheckNoToolchain:
		return "toolchain not available"
	case StaticcheckTooOld:
		return "staticcheck is built with an older Go"
	case VetFailed:
		return "go vet failed"
	case VetDependency:
		return "a package it imports does not build"
	case VetAnalyzerFailed:
		return "an analyzer of go vet failed"
	case VetNoGofmt:
		return "formatting: no gofmt in this Go's GOROOT/bin, install it there"
	case VetExcludedFile:
		return "go vet: not in this host's build"
	case StaticcheckExcludedFile:
		return "not in this host's build"
	case VetLockUnusable:
		return "lock unusable"
	case VetQueueFailed:
		return "queue not writable"
	case StaticcheckFailed:
		return "staticcheck failed"
	case StaticcheckNoPackage:
		return "a package does not load"
	case StaticcheckNoPackageMaybe:
		return "perhaps not loaded: a package does not load"
	case VetGitFailed, StaticcheckListFailed, StaticcheckGitFailed:
		return "git failed"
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
// says nothing about the next. Any other cause (no go, a git that fails, a run out of time) is one of
// the module and the machine.
func (c Cause) ofPlace() bool {
	switch c {
	case VetDependency, VetAnalyzerFailed, VetExcludedFile, StaticcheckExcludedFile,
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

// IsNotice reports whether k is a notice key made by Key.
func IsNotice(k reported.Key) bool {
	c := Cause(k.Message)
	switch c {
	case CacheMissing, SumMissing, NotProvided:
		return k.Line == 0
	}
	return k.Line == 0 && c.why() != ""
}

// Text is the one-line message of cause. A dependency cause names the module at rel, the module
// root relative to the project root ("." for the project root itself); the other causes name
// the package folders of this run instead.
func Text(rel string, cause Cause, folders []string) string {
	if why := cause.why(); why != "" {
		return notchecked.Line(why, folders...)
	}
	where := "the module at " + rel
	if rel == "." || rel == "" {
		where = "the module at the project root"
	}
	var why string
	switch cause {
	case CacheMissing:
		why = "its dependencies are not in the module cache (the hooks never download). Run go mod download there"
	case SumMissing:
		why = "go.sum or go.mod is missing entries for its dependencies. Run go mod tidy there"
	case NotProvided:
		why = "an imported package is in no required module or is not vendored. Run go get <its import path> there if go.mod does not require it (or fix a wrong import path), and go mod vendor where the module has a vendor folder"
	}
	return fmt.Sprintf("Go checks skipped in %s: %s, then the checks resume.", where, why)
}

// Unchecked collects the package folders, or files, one run left unchecked, per module and cause. The zero
// value is empty.
type Unchecked struct {
	keys    []reported.Key
	folders map[reported.Key][]place
	lines   map[reported.Key]reported.Key // the module and cause of each key, whose notices share a line
}

// place is a folder or file, and the part of its check that is missing ("" for all of it).
type place struct{ path, part string }

// Add records the folders, or files (absolute paths), of the module at root as unchecked for cause.
func (u *Unchecked) Add(root string, cause Cause, folders ...string) {
	for _, d := range folders {
		u.AddPart(root, cause, d, "")
	}
}

// AddPart is Add for one folder of which only part was not checked; the notice says so behind the
// folder.
func (u *Unchecked) AddPart(root string, cause Cause, folder, part string) {
	line, p := Key(root, cause), place{folder, part}
	k := line
	if cause.ofPlace() {
		k = Key(folder, cause)
	}
	if slices.Contains(u.folders[k], p) {
		return
	}
	if u.folders == nil {
		u.folders, u.lines = map[reported.Key][]place{}, map[reported.Key]reported.Key{}
	}
	if len(u.folders[k]) == 0 {
		u.keys = append(u.keys, k)
		u.lines[k] = line
	}
	u.folders[k] = append(u.folders[k], p)
}

// Keys are the notice keys of what was added, in the order first added: one per module and cause, or
// one per folder or file where the cause is its own.
func (u *Unchecked) Keys() []reported.Key { return u.keys }

// Append adds to text the notices of keys that still fit into the room env leaves, a line for each
// module and cause, the folders relative to cwd. A notice whose folders do not all fit names those that do and
// counts the rest. It returns the text and the keys added.
func (u *Unchecked) Append(env model.HookEnv, text, cwd string, keys []reported.Key) (string, []reported.Key) {
	var lines, added []reported.Key
	of := map[reported.Key][]reported.Key{}
	for _, k := range keys {
		line := u.lines[k]
		if len(of[line]) == 0 {
			lines = append(lines, line)
		}
		of[line] = append(of[line], k)
	}
	for _, line := range lines {
		var rel []string
		for _, k := range of[line] {
			for _, p := range u.folders[k] {
				name := gotool.RelTo(cwd, p.path)
				if p.part != "" {
					name += " (" + p.part + ")"
				}
				rel = append(rel, name)
			}
		}
		next, ok := notchecked.Append(env, text, Cause(line.Message).why(), rel)
		if !ok {
			continue
		}
		text, added = next, append(added, of[line]...)
	}
	return text, added
}
