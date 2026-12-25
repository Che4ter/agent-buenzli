package clippycommit

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// maxFindings bounds each list and set of a result (count of entries).
	maxFindings = 10000
	// maxLint and maxText are the longest lint name and message kept (unit: characters).
	maxLint, maxText = 100, 200
	// maxPath is the longest file name or package id of a line that is read (unit: bytes).
	maxPath = 4096
	// maxPlaces is how many places of one message are read (count).
	maxPlaces = 1000
	// maxKept bounds what a result holds of names, ids and texts (unit: bytes). Not measured: a
	// finding takes about 500, so real output ends at maxFindings.
	maxKept = 16 << 20
)

// compilerCode is the code of a compile error; every other code of a message is a lint.
var compilerCode = regexp.MustCompile(`^E[0-9]{4}$`)

// summary is the text of an error that only counts the ones before it.
var summary = regexp.MustCompile(`^aborting due to ([0-9]+ )?previous errors?\b`)

// place is where a message points: lines of a file.
type place struct {
	// File is as cargo names it, cleaned and with "/": relative to the workspace folder, or absolute
	// for a file outside it (a member or a module elsewhere, generated code).
	File             string
	First, Last, Col int // the lines, both included, and the column of the first
}

// finding is one message of cargo.
type finding struct {
	// Places is all that the message is about, each once: the fields never read, the imports never
	// used, a macro and where it was called. Empty for an error without a place.
	Places []place
	Lint   string // the lint's name, or the compiler's error code, which may be ""
	Text   string // the first line of the message, safe to print
}

// main is the place that stands for f: the first in the workspace's folder, else the last; false
// without one.
func (f finding) main() (place, bool) {
	if len(f.Places) == 0 {
		return place{}, false
	}
	i := slices.IndexFunc(f.Places, func(p place) bool { return inWorkspace(p.File) })
	if i < 0 {
		i = len(f.Places) - 1
	}
	return f.Places[i], true
}

// targetKey names a build of a target: the package id, the target's root file, and whether it is
// the build with the tests in it. The plain build of a library says nothing about its cfg(test) code.
type targetKey struct {
	pkg, src string
	test     bool
}

// result is what one cargo run told.
type result struct {
	findings []finding          // the lints, each once, in the order of their main place, then lint and text
	broken   map[string]finding // by package id: its first compile error
	denied   map[string]bool    // by package id: a lint at deny or forbid stopped a target of it
	seen     map[targetKey]bool // the builds that succeeded; a message does not say which build stopped
	finished bool               // cargo said how the build ended
	success  bool               // and that it succeeded
	cut      bool               // more than maxFindings or maxKept: the rest is dropped
	unread   bool               // a message of the compiler in a form that is not known
}

// decoder reads the lines of `cargo clippy --message-format=json`. The zero value is ready. Line
// is for cargoproj.Call.Line; result is called after the run.
type decoder struct {
	res   result
	known map[string]bool // the findings, as key writes them
	kept  int             // the bytes that res holds
}

// The fields of a line that are read. Every line has a reason.
type (
	wireLine struct {
		Reason  string `json:"reason"`
		Package string `json:"package_id"`
		Target  struct {
			Kind    []string `json:"kind"`
			SrcPath string   `json:"src_path"`
		} `json:"target"`
		Profile struct {
			Test bool `json:"test"`
		} `json:"profile"` // of an artifact
		Message *wireMessage `json:"message"`
		Success *bool        `json:"success"`
	}
	wireMessage struct {
		Level   string `json:"level"`
		Message string `json:"message"`
		Code    *struct {
			Code string `json:"code"`
		} `json:"code"`
		Spans []wireSpan `json:"spans"`
	}
	wireSpan struct {
		File      string `json:"file_name"`
		First     int    `json:"line_start"`
		Last      int    `json:"line_end"`
		Col       int    `json:"column_start"`
		Primary   bool   `json:"is_primary"`
		Expansion *struct {
			Span *wireSpan `json:"span"` // where the macro was called
		} `json:"expansion"`
	}
)

// Line reads one line of cargo's standard output. A line that is no message of cargo's, which a
// procedural macro may print, is skipped.
func (d *decoder) Line(line []byte) {
	var l wireLine
	if err := json.Unmarshal(line, &l); err != nil {
		if bytes.Contains(line, []byte(`"compiler-message"`)) {
			d.res.unread = true
		}
		return
	}
	if len(l.Package) > maxPath || len(l.Target.SrcPath) > maxPath {
		d.res.unread = true
		return
	}
	switch l.Reason {
	case "compiler-message":
		d.message(l)
	case "compiler-artifact":
		d.see(l)
	case "build-finished":
		if l.Success != nil {
			d.res.finished, d.res.success = true, *l.Success
		}
	}
}

// see records the artifact l. That of a build script is no proof that anything of its package was
// compiled.
func (d *decoder) see(l wireLine) {
	if l.Package == "" || l.Target.SrcPath == "" || slices.Contains(l.Target.Kind, "custom-build") {
		return
	}
	put(d, &d.res.seen, targetKey{l.Package, l.Target.SrcPath, l.Profile.Test}, true, len(l.Package)+len(l.Target.SrcPath))
}

// room takes n bytes of what the result may hold; false when they are not left.
func (d *decoder) room(n int) bool {
	if d.kept+n > maxKept {
		d.res.cut = true
		return false
	}
	d.kept += n
	return true
}

// put sets m[k] to v, which hold size bytes, unless m or the result is full.
func put[K comparable, V any](d *decoder, m *map[K]V, k K, v V, size int) {
	if *m == nil {
		*m = map[K]V{}
	}
	if _, ok := (*m)[k]; !ok && len(*m) >= maxFindings {
		d.res.cut = true
		return
	}
	if d.room(size) {
		(*m)[k] = v
	}
}

func (d *decoder) message(l wireLine) {
	m := l.Message
	if m == nil {
		d.res.unread = true
		return
	}
	code := ""
	if m.Code != nil {
		code = cargoproj.OneLine(m.Code.Code, maxLint)
	}
	switch {
	// "error: internal compiler error" is the compiler's own crash.
	case strings.HasPrefix(m.Level, "error"):
		// Releases such as 1.80 sum up each failed target in one more error.
		if m.Level == "error" && code == "" && len(m.Spans) == 0 && summary.MatchString(m.Message) {
			return
		}
		if m.Level != "error" || code == "" || compilerCode.MatchString(code) {
			d.breaks(l.Package, d.read(m, code))
			return
		}
		put(d, &d.res.denied, l.Package, true, len(l.Package))
		d.add(m, code)
	case m.Level == "warning":
		// Without a code it is a summary; with a compiler's code it is about the configuration
		// (E0602, an unknown lint).
		if code != "" && !compilerCode.MatchString(code) {
			d.add(m, code)
		}
	case m.Level == "note", m.Level == "help", m.Level == "failure-note":
	default:
		d.res.unread = true
	}
}

// crateDocs is the text of the lints that ask for documentation of the whole crate.
const crateDocs = "missing documentation for the crate"

// read is the message as a finding with the places of its primary spans. A span that a macro made is
// followed to where the macro was called: each step is a place, except in the standard library's
// files, which are not on this machine under that name.
func (d *decoder) read(m *wireMessage, code string) finding {
	text, _, _ := strings.Cut(m.Message, "\n")
	f := finding{Lint: code, Text: cargoproj.OneLine(text, maxText)}
	for i := range m.Spans {
		if !m.Spans[i].Primary {
			continue
		}
		for s := &m.Spans[i]; s != nil; {
			var call *wireSpan
			if s.Expansion != nil {
				call = s.Expansion.Span
			}
			if call == nil || !strings.HasPrefix(s.File, "<") && !strings.HasPrefix(s.File, "/rustc/") {
				d.addPlace(&f, s)
			}
			s = call
		}
	}
	return f
}

// addPlace adds the place of s to f, unless f has it.
func (d *decoder) addPlace(f *finding, s *wireSpan) {
	if s.File == "" || len(s.File) > maxPath || s.First < 1 || s.Last < s.First {
		d.res.unread = true
		return
	}
	p := place{File: slashed(s.File), First: s.First, Last: s.Last, Col: s.Col}
	// A lint about the whole crate spans its root file from the first item to the end: that is not a
	// finding at every line of it.
	if f.Text == crateDocs && (f.Lint == "missing_docs" || f.Lint == "clippy::missing_docs_in_private_items") {
		p.Last = p.First
	}
	switch {
	case slices.Contains(f.Places, p):
	case len(f.Places) == maxPlaces:
		d.res.unread = true
	default:
		f.Places = append(f.Places, p)
	}
}

// slashed is the file name of a span, clean and with "/". Clippy names its configuration by the
// resolved path, which on Windows starts with `\\?\`: that prefix goes, before a drive letter.
func slashed(file string) string {
	file = filepath.ToSlash(file)
	if rest, ok := strings.CutPrefix(file, "//?/"); ok && len(rest) > 1 && rest[1] == ':' {
		file = rest
	}
	return path.Clean(file)
}

// inWorkspace reports whether file is named as cargo names the files of the workspace: relative.
// The standard library's are absolute with "/" on every system, or are no path ("<… macros>").
func inWorkspace(file string) bool {
	return file != "" && !filepath.IsAbs(file) && !strings.HasPrefix(file, "/") && !strings.HasPrefix(file, "<")
}

// placeSize is about what a place takes beside its file name (unit: bytes).
const placeSize = 40

// size is the bytes that f holds, about.
func (f finding) size() int {
	n := len(f.Lint) + len(f.Text)
	for _, p := range f.Places {
		n += len(p.File) + placeSize
	}
	return n
}

// breaks records the compile error f of the package pkg. Of several the first by place is kept,
// since cargo's builds run in parallel.
func (d *decoder) breaks(pkg string, f finding) {
	if old, ok := d.res.broken[pkg]; ok && !before(f, old) {
		return
	}
	put(d, &d.res.broken, pkg, f, len(pkg)+f.size())
}

// before reports whether a comes before b: a finding with a place before one without.
func before(a, b finding) bool {
	if (len(a.Places) == 0) != (len(b.Places) == 0) {
		return len(b.Places) == 0
	}
	return order(a, b) < 0
}

func order(a, b finding) int {
	p, _ := a.main()
	q, _ := b.main()
	return cmp.Or(cmp.Compare(p.File, q.File), cmp.Compare(p.First, q.First), cmp.Compare(p.Col, q.Col),
		cmp.Compare(a.Lint, b.Lint), cmp.Compare(a.Text, b.Text), cmp.Compare(p.Last, q.Last))
}

// add keeps the lint as a finding, unless it has no place or is there already: a library and its
// test build report the same.
func (d *decoder) add(m *wireMessage, code string) {
	f := d.read(m, code)
	if len(f.Places) == 0 {
		return
	}
	key := fmt.Sprintf("%q", []any{f.Lint, f.Text, f.Places})
	if d.known[key] {
		return
	}
	if len(d.res.findings) >= maxFindings {
		d.res.cut = true
		return
	}
	if !d.room(f.size() + len(key)) {
		return
	}
	if d.known == nil {
		d.known = map[string]bool{}
	}
	d.known[key] = true
	d.res.findings = append(d.res.findings, f)
}

// result is what the lines told.
func (d *decoder) result() result {
	r := d.res
	r.findings = slices.Clone(r.findings)
	slices.SortStableFunc(r.findings, order)
	return r
}
