// Package specresolve is the Elixir resolver of `buenzli spec-check` (SPEC-02): it recognises
// module and function names in a backtick span and looks them up in the project's .ex files.
//
// Two steps (rule INPUT-04). The coarse step reads only lines that mention defmodule, def or
// defdelegate; a name counts as found only by the stricter match on the parsed line: `defmodule
// <Exact.Name> do` for a module, `def <fun>(` / `def <fun> ` / `defdelegate <fun>(` with the arity
// for `Mod.fun/arity` inside that module. `defp` never counts (a spec names public functions); a
// comment line and a heredoc line never count. Read limits (rule INPUT-03): 1 MiB per file, 20,000
// files walked; `deps/` and `_build/` at the root and `.git/` and `node_modules/` anywhere are
// skipped. Every skip (a cap, an unreadable folder or file, a cancelled context) marks the index
// incomplete and logs one line (rule INPUT-01); a name not found in an incomplete index is a note,
// never a finding.
//
// A module that is neither in the project nor in one of the project's own namespaces (the first
// name segment of the modules under lib/ and apps/*/lib, minus the Elixir/OTP roots of
// stdlibRoots) is a dependency or the standard library: it is looked up under deps/*/lib when
// deps/ exists; not found there, or without deps/, it is a note, never a finding. A typo in the
// first segment of a name is therefore a note. A bare `fun/arity` resolves inside the row's Screen module when that cell names exactly
// one existing module; otherwise it is a note.
package specresolve

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

// Detector is the name of the stack's detector (stacks/elixir/stack.toml `detect`; a test pins it).
const Detector = "elixir.mix_root"

// maxFiles caps the .ex files one index reads (count of files; rule INPUT-03); past it the index is
// incomplete.
const maxFiles = 20000

// stdlibRoots are the first name segments of Elixir and OTP modules; a module under one of them
// never makes the segment an own namespace (a Mix task is `Mix.Tasks.X`, not a project `Mix`).
var stdlibRoots = map[string]bool{
	"Access": true, "Agent": true, "Application": true, "Atom": true, "Base": true, "Behaviour": true,
	"Bitwise": true, "Calendar": true, "Code": true, "Collectable": true, "Config": true,
	"DateTime": true, "Date": true, "DynamicSupervisor": true, "EEx": true, "Enum": true,
	"Enumerable": true, "Exception": true, "ExUnit": true, "File": true, "Float": true,
	"Function": true, "GenServer": true, "IO": true, "Inspect": true, "Integer": true,
	"Kernel": true, "Keyword": true, "List": true, "Logger": true, "Macro": true, "Map": true,
	"MapSet": true, "Mix": true, "Module": true, "NaiveDateTime": true, "Node": true,
	"OptionParser": true, "Path": true, "Port": true, "Process": true, "Protocol": true,
	"Range": true, "Regex": true, "Registry": true, "Stream": true, "String": true,
	"Supervisor": true, "System": true, "Task": true, "Time": true, "Tuple": true, "URI": true,
	"Version": true,
}

var (
	moduleName = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]*(\.[A-Z][A-Za-z0-9_]*)*$`)
	modFunName = regexp.MustCompile(`^([A-Z][A-Za-z0-9_]*(?:\.[A-Z][A-Za-z0-9_]*)*)\.([a-z_][A-Za-z0-9_]*[?!]?)/(\d+)$`)
	bareFun    = regexp.MustCompile(`^([a-z_][A-Za-z0-9_]*[?!]?)/(\d+)$`)
	codeSpan   = regexp.MustCompile("`([^`]+)`")
	defModule  = regexp.MustCompile(`^(\s*)defmodule\s+([A-Z][A-Za-z0-9_.]*)\s+do\b`)
	defModule1 = regexp.MustCompile(`^(\s*)defmodule\s+([A-Z][A-Za-z0-9_.]*)\s*,\s*do:`)
	defFun     = regexp.MustCompile(`^\s*(def|defp|defdelegate)\s+([a-z_][A-Za-z0-9_]*[?!]?)(.*)$`)
	libPath    = regexp.MustCompile(`^(lib|apps/[^/]+/lib)/`)
)

type module struct {
	public  map[string]map[int]bool
	private map[string]bool
}

type index struct {
	mods map[string]*module
	ns   map[string]bool // own namespaces: first segments of the modules under lib/ and apps/*/lib
	err  error           // set when anything was not read: the answer is "could not tell"
}

type resolver struct {
	mu       sync.Mutex
	repo     map[string]*index
	deps     map[string]*index
	maxFiles int // the file cap of one index (New: maxFiles)
}

// New returns the resolver of the "elixir" stack (wired in core/go/cmd/buenzli).
func New() speccheck.Resolver { return newResolver(maxFiles) }

// newResolver is a resolver whose indexes read at most limit files each.
func newResolver(limit int) *resolver {
	return &resolver{repo: map[string]*index{}, deps: map[string]*index{}, maxFiles: limit}
}

// Names recognises `Mod.Sub` (module), `Mod.fun/arity` and `fun/arity` (function).
func (*resolver) Names(span string) []speccheck.Name {
	span = strings.TrimSpace(span)
	switch {
	case modFunName.MatchString(span):
		return []speccheck.Name{{Text: span, Kind: "function"}}
	case bareFun.MatchString(span):
		return []speccheck.Name{{Text: span, Kind: "function"}}
	case moduleName.MatchString(span) && hasLower(span):
		return []speccheck.Name{{Text: span, Kind: "module"}}
	}
	return nil
}

func hasLower(s string) bool { return strings.ToUpper(s) != s }

func (r *resolver) Resolve(ctx context.Context, root string, n speccheck.Name) (bool, error) {
	repo := r.repoIndex(ctx, root)
	if n.Kind == "module" {
		_, _, err := r.lookup(ctx, root, repo, n.Text)
		return err == nil, err
	}
	if m := modFunName.FindStringSubmatch(n.Text); m != nil {
		arity, _ := strconv.Atoi(m[3])
		return r.function(ctx, root, repo, m[1], m[2], arity)
	}
	m := bareFun.FindStringSubmatch(n.Text)
	if m == nil {
		return true, nil
	}
	arity, _ := strconv.Atoi(m[2])
	var screens []string
	for _, sm := range codeSpan.FindAllStringSubmatch(n.Context, -1) {
		if moduleName.MatchString(strings.TrimSpace(sm[1])) && hasLower(sm[1]) {
			screens = append(screens, strings.TrimSpace(sm[1]))
		}
	}
	if len(screens) != 1 || repo.mods[screens[0]] == nil {
		return false, &speccheck.NoteError{Msg: "`" + n.Text + "` has no unique existing Screen module in its row"}
	}
	return r.function(ctx, root, repo, screens[0], m[1], arity)
}

func incomplete(ix *index) error {
	return &speccheck.NoteError{Msg: ix.err.Error(), Transient: true}
}

// lookup finds a module in the project, else (a dependency name) in deps/*/lib. It returns the
// index the module came from. Not found in an incomplete index is a note, never a finding.
func (r *resolver) lookup(ctx context.Context, root string, repo *index, name string) (*module, *index, error) {
	if mod := repo.mods[name]; mod != nil {
		return mod, repo, nil
	}
	if repo.err != nil {
		return nil, nil, incomplete(repo)
	}
	first := name
	if i := strings.IndexByte(name, '.'); i >= 0 {
		first = name[:i]
	}
	if repo.ns[first] {
		return nil, nil, &speccheck.MissingError{Msg: "no `defmodule " + name + " do` in the project"}
	}
	deps := r.depsIndex(ctx, root)
	if deps == nil {
		return nil, nil, &speccheck.NoteError{Msg: name + " is not in this project and deps/ is absent (a dependency or the standard library?)"}
	}
	if mod := deps.mods[name]; mod != nil {
		return mod, deps, nil
	}
	if deps.err != nil {
		return nil, nil, incomplete(deps)
	}
	return nil, nil, &speccheck.NoteError{Msg: name + " is in neither lib/ nor deps/*/lib (the standard library or a missing dependency?)"}
}

func (r *resolver) function(ctx context.Context, root string, repo *index, modName, fun string, arity int) (bool, error) {
	mod, ix, err := r.lookup(ctx, root, repo, modName)
	if err != nil {
		return false, err
	}
	if mod.public[fun][arity] {
		return true, nil
	}
	if ix.err != nil {
		return false, incomplete(ix) // the function may be in a file not read
	}
	if ar := mod.public[fun]; len(ar) > 0 {
		var list []string
		for a := range ar {
			list = append(list, fun+"/"+strconv.Itoa(a))
		}
		slices.Sort(list)
		return false, &speccheck.MissingError{Msg: modName + " defines " + strings.Join(list, ", ") + " only, not " + fun + "/" + strconv.Itoa(arity)}
	}
	if mod.private[fun] {
		return false, &speccheck.MissingError{Msg: modName + " defines " + fun + " only as defp (private; a spec names public functions)"}
	}
	return false, &speccheck.MissingError{Msg: modName + " has no public function " + fun}
}

func (r *resolver) repoIndex(ctx context.Context, root string) *index {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ix, ok := r.repo[root]; ok {
		return ix
	}
	ix := walk(ctx, root, []string{root}, true, r.maxFiles)
	if ctx.Err() == nil {
		r.repo[root] = ix
	}
	return ix
}

// depsIndex is nil when root/deps does not exist. A deps/ that cannot be read (permission, not a
// folder) is an empty index with err set, logged once and cached, so the answer is "could not tell".
func (r *resolver) depsIndex(ctx context.Context, root string) *index {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ix, ok := r.deps[root]; ok {
		return ix
	}
	deps := filepath.Join(root, "deps")
	entries, err := os.ReadDir(deps)
	if fileio.IsNotExist(err, deps) {
		return nil
	}
	if err != nil {
		speccheck.LogSkipped(ctx, "deps", err)
		ix := &index{mods: map[string]*module{}, ns: map[string]bool{},
			err: errors.New("not all files were read (deps/ could not be read); a name may be in a file not read")}
		r.deps[root] = ix
		return ix
	}
	var libs []string
	for _, e := range entries {
		if e.IsDir() {
			libs = append(libs, filepath.Join(root, "deps", e.Name(), "lib"))
		}
	}
	ix := walk(ctx, root, libs, false, r.maxFiles)
	if ctx.Err() == nil {
		r.deps[root] = ix
	}
	return ix
}

// walk indexes the .ex files under starts. project: the walk is of the project root, where `deps/`
// and `_build/` at the root are skipped (deeper ones are project folders); `.git/` and
// `node_modules/` are skipped anywhere. Past limit files the walk stops and the index is incomplete.
func walk(ctx context.Context, root string, starts []string, project bool, limit int) *index {
	ix := &index{mods: map[string]*module{}, ns: map[string]bool{}}
	files := 0
	skip := func(rel string, err error, why string) {
		if ix.err == nil {
			ix.err = fmt.Errorf("not all files were read (%s); a name may be in a file not read", why)
		}
		speccheck.LogSkipped(ctx, rel, err)
	}
	for _, start := range starts {
		// The callback never returns an error, so WalkDir returns nil.
		_ = filepath.WalkDir(start, func(path string, d fs.DirEntry, err error) error {
			rel, rerr := filepath.Rel(root, path)
			if rerr != nil {
				rel = path
			}
			rel = filepath.ToSlash(rel)
			if cerr := ctx.Err(); cerr != nil {
				skip(rel, cerr, "cancelled")
				return filepath.SkipAll
			}
			if err != nil {
				if fileio.IsNotExist(err, path) && path == start && !project {
					return nil // a dependency without lib/
				}
				skip(rel, err, "a folder or file could not be read")
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".git" || name == "node_modules" || (project && (name == "deps" || name == "_build") && filepath.Dir(path) == root) {
					return fs.SkipDir
				}
				return nil
			}
			files++
			if files > limit {
				skip(rel, fmt.Errorf("more than %d files", limit), fmt.Sprintf("stopped after %d files", limit))
				return filepath.SkipAll
			}
			if !strings.HasSuffix(path, ".ex") {
				return nil
			}
			data, ok, err := speccheck.ReadCapped(path)
			if err == nil && !ok {
				err = fmt.Errorf("larger than %d bytes", speccheck.MaxFileBytes)
			}
			if err != nil {
				skip(rel, err, "a file could not be read")
				return nil
			}
			parse(ix, string(data), project && libPath.MatchString(rel))
			return nil
		})
	}
	return ix
}

type frame struct {
	indent int
	name   string
}

// parse indexes one file: the modules it defines and their public functions (coarse step: only
// lines that mention defmodule, def or defdelegate are matched; strict step: the regexps above).
// own: the file is under lib/, so its modules' first segments are own namespaces.
func parse(ix *index, src string, own bool) {
	// mixscan blanks every comment, string, heredoc, sigil and ?c literal (a `"""` inside a
	// comment opens no heredoc), so only code is matched
	scanned := mixscan.Decode([]byte(src))
	lines := make([]string, len(scanned))
	for k, l := range scanned {
		lines[k] = l.Code
	}
	var stack []frame
	addModule := func(name string) {
		if ix.mods[name] == nil {
			ix.mods[name] = &module{public: map[string]map[int]bool{}, private: map[string]bool{}}
		}
		first := name
		if i := strings.IndexByte(name, '.'); i >= 0 {
			first = name[:i]
		}
		if own && !stdlibRoots[first] {
			ix.ns[first] = true
		}
	}
	for i, line := range lines {
		parseLine(ix, lines, i, line, &stack, addModule)
	}
}

func parseLine(ix *index, lines []string, i int, line string, stack *[]frame, addModule func(string)) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return
	}
	indent := len(line) - len(strings.TrimLeft(line, " \t"))
	if trimmed == "end" {
		if n := len(*stack); n > 0 && (*stack)[n-1].indent == indent {
			*stack = (*stack)[:n-1]
		}
		return
	}
	if !strings.Contains(line, "def") {
		return
	}
	pop := func() {
		for len(*stack) > 0 && (*stack)[len(*stack)-1].indent >= indent {
			*stack = (*stack)[:len(*stack)-1]
		}
	}
	outer := func(name string) string {
		if n := len(*stack); n > 0 {
			return (*stack)[n-1].name + "." + name
		}
		return name
	}
	if m := defModule.FindStringSubmatch(line); m != nil {
		pop()
		name := outer(m[2])
		*stack = append(*stack, frame{indent, name})
		addModule(name)
		return
	}
	if m := defModule1.FindStringSubmatch(line); m != nil {
		pop()
		addModule(outer(m[2])) // `defmodule X, do: ...` has no body of its own to index
		return
	}
	m := defFun.FindStringSubmatch(line)
	if m == nil || len(*stack) == 0 {
		return
	}
	mod := ix.mods[(*stack)[len(*stack)-1].name]
	lo, hi := 0, 0
	if strings.HasPrefix(m[3], "(") {
		rest := m[3]
		for j := i + 1; j < len(lines) && j < i+40 && !balanced(rest); j++ {
			rest += "\n" + lines[j]
		}
		lo, hi = arities(rest)
	}
	if m[1] == "defp" {
		mod.private[m[2]] = true
		return
	}
	if mod.public[m[2]] == nil {
		mod.public[m[2]] = map[int]bool{}
	}
	for a := lo; a <= hi; a++ {
		mod.public[m[2]][a] = true
	}
}

// balanced reports whether the first parenthesis of s is closed.
func balanced(s string) bool {
	depth := 0
	inStr := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inStr:
			if c == '\\' {
				i++
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '<' && i+1 < len(s) && s[i+1] == '<':
			depth++
			i++
		case c == '>' && i+1 < len(s) && s[i+1] == '>' && depth > 1:
			depth--
			i++
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

// arities counts the arguments inside the first parenthesis of s: the minimum (without defaults)
// and the maximum. A binary `<<a, b>>` is one argument.
func arities(s string) (lo, hi int) {
	depth := 0
	inStr := false
	args, defaults := 0, 0
	nonEmpty := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inStr:
			if c == '\\' {
				i++
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr, nonEmpty = true, true
		case c == '<' && i+1 < len(s) && s[i+1] == '<':
			depth++
			i++
			nonEmpty = true
		case c == '>' && i+1 < len(s) && s[i+1] == '>' && depth > 1:
			depth--
			i++
		case c == '(' || c == '[' || c == '{':
			depth++
			if depth > 1 {
				nonEmpty = true
			}
		case c == ')' || c == ']' || c == '}':
			depth--
			if depth == 0 {
				if nonEmpty {
					args++
				}
				return args - defaults, args
			}
		case c == ',' && depth == 1:
			args++
		case c == '\\' && depth == 1 && i+1 < len(s) && s[i+1] == '\\':
			defaults++
			i++
		case c != ' ' && c != '\t' && c != '\n' && c != '\r':
			nonEmpty = true
		}
	}
	return args - defaults, args
}
