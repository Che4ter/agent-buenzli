// Package rulerequest reads what a stack's own build tool tells fetch-rules about a project: one
// versioned JSON file with what only that tool knows, namely where the playbook and the packages lie
// and at which version, the apps of the project, the edits of upstream texts and lists of files.
package rulerequest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// Version is the one version of the file that Read takes.
const Version = 1

// MaxBytes caps the file (unit: bytes; policy).
const MaxBytes = 4 << 20

// Request is the content of the file.
type Request struct {
	Version int `json:"version"`
	// By is the command that made the request: it stands in the header of the files that are written
	// for it, and a message names it as the command to run again. Formerly are the names it had.
	By       string   `json:"by"`
	Formerly []string `json:"formerly"`
	Playbook Package  `json:"playbook"` // its version is the full commit sha
	// App is the name of the project's one app; Apps are those of an umbrella. One of them is set.
	App      string    `json:"app"`
	Apps     []App     `json:"apps"`
	Packages []Package `json:"packages"`
	Edits    []Edit    `json:"edits"`
	// Lists are the files, slash-separated and relative to the project, that a shorthand of the
	// config stands for, by shorthand.
	Lists map[string][]string `json:"lists"`
}

// Package is a dependency: its name, its folder (absolute) and the version the project locks.
type Package struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Version string `json:"version"`
}

// App is one app of an umbrella: its name and its folder, slash-separated and relative to the
// project.
type App struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// An Error is the refusal of a request or of one of its edits.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Kind is errkind.Refused: the message says what was refused.
func (e *Error) Kind() errkind.Kind { return errkind.Refused }

func errf(format string, a ...any) *Error { return &Error{fmt.Sprintf(format, a...)} }

var (
	sha     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	appName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	// word is what can stand as one field of a generated header.
	word = regexp.MustCompile(`^\S+$`)
	by   = regexp.MustCompile(`^[^;\s]+( [^;\s]+)*$`)
)

// Read reads and checks the request at path. A content it does not take is an *Error.
func Read(path string) (*Request, error) {
	data, err := fileio.Read(path, MaxBytes)
	if err != nil {
		return nil, fmt.Errorf("read the request: %w", err)
	}
	return parse(data)
}

func parse(data []byte) (*Request, error) {
	var version struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &version); err != nil {
		return nil, errf("the request is not the expected JSON: %v", err)
	}
	if version.Version != Version {
		return nil, errf("the request has version %d; this binary reads version %d: the binary and the package that calls it are of different releases", version.Version, Version)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	r := &Request{}
	if err := dec.Decode(r); err != nil {
		return nil, errf("the request is not the expected JSON: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errf("the request holds more than one JSON value")
	}
	if err := r.check(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Request) check() error {
	for _, name := range append([]string{r.By}, r.Formerly...) {
		if !by.MatchString(name) {
			return errf("the request names the command %q, which cannot stand in a generated header", name)
		}
	}
	if !sha.MatchString(r.Playbook.Version) {
		return errf("the playbook must be locked at the full 40-character sha of a commit, got %q", r.Playbook.Version)
	}
	for _, p := range append([]Package{r.Playbook}, r.Packages...) {
		if !word.MatchString(p.Name) || !word.MatchString(p.Version) || !filepath.IsAbs(p.Path) {
			return errf("the request needs a name, a version and an absolute folder for each package, got %q, %q and %q", p.Name, p.Version, p.Path)
		}
	}
	if (r.App == "") == (len(r.Apps) == 0) {
		return errf("the request needs either `app` or `apps`")
	}
	if r.App != "" && !appName.MatchString(r.App) {
		return errf("the request has the app name %q", r.App)
	}
	for _, a := range r.Apps {
		if !appName.MatchString(a.Name) || !filepath.IsLocal(a.Path) || strings.Contains(a.Path, `\`) {
			return errf("the request has the app %q in the folder %q; a folder is relative to the project and below it", a.Name, a.Path)
		}
	}
	for i, e := range r.Edits {
		if problem := e.problem(); problem != "" {
			return errf("edit #%d: %s", i+1, problem)
		}
	}
	return nil
}

// Package returns the package with that name.
func (r *Request) Package(name string) (p Package, ok bool) {
	i := slices.IndexFunc(r.Packages, func(p Package) bool { return p.Name == name })
	if i < 0 {
		return Package{}, false
	}
	return r.Packages[i], true
}

// Wrote reports whether the header name generator is one of the command that made the request.
func (r *Request) Wrote(generator string) bool {
	return generator == r.By || slices.Contains(r.Formerly, generator)
}
