package golden

// The golden runner: one case file is one tree, a list of calls and what each call must do. The
// format is documented in harnesses/test/fixtures/golden/README.md; every key of the structs
// below has a line there (TestREADMEDocumentsEveryKey).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

// callTimeout bounds one hook process, stepTimeout one git or sh step of the runner, and waitDelay
// how long a finished or killed process is waited for before its pipes are closed (a grandchild
// that still holds stdout never blocks Wait; unit: time.Duration).
const (
	callTimeout = 60 * time.Second
	stepTimeout = 60 * time.Second
	waitDelay   = 5 * time.Second
)

// errStepTimeout is runBounded's error for a process that ran out of its time.
var errStepTimeout = errors.New("timed out")

// runBounded runs cmd (made with exec.CommandContext on ctx) in its own process group, killed with
// its children when ctx ends (errStepTimeout); every runner subprocess goes through it.
func runBounded(ctx context.Context, cmd *exec.Cmd) error {
	confine(cmd)
	err := start(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errStepTimeout
	}
	return err
}

// mustNotTimeOut fails the test naming the case and the step when err is errStepTimeout.
func mustNotTimeOut(t *testing.T, err error, step string) {
	t.Helper()
	if errors.Is(err, errStepTimeout) {
		t.Fatalf("case %s: %s timed out", t.Name(), step)
	}
}

// Case is one golden case file.
type Case struct {
	Name       string                    `json:"name"`
	From       []string                  `json:"from"`
	Project    string                    `json:"project"`
	ProjectDir string                    `json:"project_dir"`
	ProjectGit *bool                     `json:"project_git"`
	PluginDir  string                    `json:"plugin_dir"`
	Dispatch   string                    `json:"dispatch"`
	Options    map[string]map[string]any `json:"options"`
	Bundle     map[string]string         `json:"bundle"`
	Steps      []Step                    `json:"steps"`
	Env        map[string]*string        `json:"env"`
	Calls      []Call                    `json:"calls"`
}

// Step is one setup action: exactly one verb key plus its parameters.
type Step struct {
	Write    *string   `json:"write"`
	Mkdir    *string   `json:"mkdir"`
	Symlink  *string   `json:"symlink"`
	Chmod    *string   `json:"chmod"`
	Touch    *string   `json:"touch"`
	Remove   *string   `json:"remove"`
	Git      []string  `json:"git"`
	Bin      *string   `json:"bin"`
	PathOnly *[]string `json:"path_only"`
	Text     string    `json:"text"`
	PadTo    int       `json:"pad_to"`
	To       string    `json:"to"`
	Mode     string    `json:"mode"`
	Mtime    *int64    `json:"mtime"`
	Script   string    `json:"script"`
	Sh       *string   `json:"sh"`
}

// Call is one hook run.
type Call struct {
	Subcommand   string             `json:"subcommand"`
	Args         []string           `json:"args"`
	Harness      string             `json:"harness"`
	Event        string             `json:"event"`
	PayloadFile  string             `json:"payload_file"`
	Payload      map[string]any     `json:"payload"`
	PayloadRaw   *string            `json:"payload_raw"`
	PayloadHex   *string            `json:"payload_hex"`
	PayloadSet   map[string]any     `json:"payload_set"`
	PayloadUnset []string           `json:"payload_unset"`
	PayloadSize  int                `json:"payload_size"`
	Env          map[string]*string `json:"env"`
	Steps        []Step             `json:"steps"`
	Expect       Expect             `json:"expect"`
}

// Expect is what a call must produce.
type Expect struct {
	Exit             *int                       `json:"exit"`
	Stdout           json.RawMessage            `json:"stdout"`
	StdoutIsResponse bool                       `json:"stdout_is_response"`
	StdoutText       *StdoutTextExpect          `json:"stdout_text"`
	ProjectUnchanged bool                       `json:"project_unchanged"`
	ElapsedMaxMS     *int                       `json:"elapsed_max_ms"`
	Context          *ContextExpect             `json:"context"`
	Stderr           *StderrExpect              `json:"stderr"`
	Log              []map[string]any           `json:"log"`
	LogAbsent        []map[string]any           `json:"log_absent"`
	Record           json.RawMessage            `json:"record"`
	InstructionsLog  json.RawMessage            `json:"instructions_log"`
	Files            map[string]json.RawMessage `json:"files"`
}

// ContextExpect checks the parsed hookSpecificOutput of stdout.
type ContextExpect struct {
	Event          string   `json:"event"`
	Equals         *string  `json:"equals"`
	Contains       []string `json:"contains"`
	NotContains    []string `json:"not_contains"`
	LengthMaxUTF16 *int     `json:"length_max_utf16"`
	LengthMaxBytes *int     `json:"length_max_bytes"`
	LengthUTF16    *int     `json:"length_utf16"`
	LengthBytes    *int     `json:"length_bytes"`
	LengthMinBytes *int     `json:"length_min_bytes"`
	EveryLineMatch string   `json:"every_line_matches"`
}

// StdoutTextExpect checks plain-text stdout (the `explain` subcommand).
type StdoutTextExpect struct {
	Contains    []string `json:"contains"`
	NotContains []string `json:"not_contains"`
	InOrder     []string `json:"in_order"`
}

// StderrExpect checks stderr.
type StderrExpect struct {
	Empty    bool     `json:"empty"`
	Equals   *string  `json:"equals"`
	Contains []string `json:"contains"`
}

// harness is what a mode needs to run a case.
type harness struct {
	repo   string // the repository root
	binary func(t *testing.T) string
	git    string
}

type tree struct {
	t        *testing.T
	h        *harness
	c        *Case
	root     string
	plugin   string
	hooks    string
	project  string
	home     string
	state    string
	data     string
	bin      string
	record   string
	log      string
	pathOnly string
	logOff   int64
	recOff   int64
	instOff  int64
	repl     *strings.Replacer
}

type result struct {
	stdout, stderr string
	exit           int
	log            []map[string]any
	record         []map[string]any
	instlog        []map[string]any
}

func loadCase(path string) (*Case, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	var c Case
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	if c.Name != strings.TrimSuffix(filepath.Base(path), ".json") {
		return nil, fmt.Errorf("name %q is not the file name", c.Name)
	}
	return &c, nil
}

func decodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func newTree(t *testing.T, h *harness, c *Case) *tree {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := &tree{t: t, h: h, c: c, root: base}
	pluginDir := "plugin"
	if c.PluginDir != "" {
		pluginDir = c.PluginDir
	}
	projectDir := "project"
	if c.ProjectDir != "" {
		projectDir = c.ProjectDir
	}
	tr.plugin = filepath.Join(base, pluginDir)
	tr.hooks = filepath.Join(tr.plugin, "hooks")
	tr.project = filepath.Join(base, projectDir)
	tr.home = filepath.Join(base, "home")
	tr.state = filepath.Join(base, "state")
	tr.data = filepath.Join(base, "data")
	tr.bin = filepath.Join(base, "bin")
	tr.record = filepath.Join(base, "record.jsonl")
	tr.log = filepath.Join(base, "hook.log")
	for _, d := range []string{tr.hooks, tr.project, tr.home, tr.state, tr.data, tr.bin} {
		must(t, os.MkdirAll(d, 0o755))
	}
	launcher := filepath.Join(tr.plugin, "bin", "buenzli")
	goRoot, goCache := goToolchain(t)
	version, err := os.ReadFile(filepath.Join(repoRoot, "VERSION"))
	must(t, err)
	tr.repl = strings.NewReplacer("@GOROOT@", goRoot, "@GOCACHE@", goCache, "@PROJECT_Q@", posixQuote(tr.project), "@DATA_Q@", posixQuote(tr.data),
		"@LAUNCHER_Q@", posixQuote(launcher), "@PROJECT@", tr.project, "@DATA@", tr.data, "@HOME@", tr.home,
		"@STATE@", tr.state, "@BIN@", tr.bin, "@LOG@", tr.log, "@RECORD@", tr.record, "@HOOKS@", tr.hooks,
		"@PLUGIN@", tr.plugin, "@VERSION@", strings.TrimSpace(string(version)))
	tr.buildTree()
	if c.Project != "" {
		tr.copyProject(c.Project)
		if c.ProjectGit == nil || *c.ProjectGit {
			tr.initGit()
		}
	}
	tr.runSteps(c.Steps)
	return tr
}

// posixQuote is s as one POSIX shell word in single quotes (a `'` inside closes the quote, adds \' and reopens it).
func posixQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// expand replaces the placeholders in every string of a decoded JSON value.
func (tr *tree) expand(v any) any {
	switch x := v.(type) {
	case string:
		return tr.repl.Replace(x)
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = tr.expand(x[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = tr.expand(val)
		}
		return out
	}
	return v
}

func (tr *tree) path(p string) string {
	p = tr.repl.Replace(p)
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(tr.project, p)
}

// buildTree writes the plugin tree: the binary, dispatch.json and the bundle files.
func (tr *tree) buildTree() {
	t := tr.t
	bin := tr.h.binary(t)
	dst := filepath.Join(tr.plugin, "bin", "buenzli-"+runtime.GOOS+"-"+runtime.GOARCH)
	must(t, os.MkdirAll(filepath.Dir(dst), 0o755))
	copyFile(t, bin, dst, 0o755)
	// bin/buenzli stands in for the launcher: the command the setup check prints ({buenzli}) runs
	// the binary itself, so a later call or an `sh` step can run it.
	copyFile(t, bin, filepath.Join(tr.plugin, "bin", "buenzli"), 0o755)
	files := filepath.Join(tr.h.repo, "harnesses", "test", "fixtures", "golden", "dispatch-files")
	if tr.c.Dispatch != "" {
		raw, err := os.ReadFile(filepath.Join(files, tr.c.Dispatch))
		must(t, err)
		doc, err := decodeJSON(raw)
		must(t, err)
		obj, ok := doc.(map[string]any)
		if !ok {
			t.Fatalf("dispatch file %s is not an object", tr.c.Dispatch)
		}
		tr.applyOptions(obj)
		out := tr.expand(obj)
		data, err := json.Marshal(out)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(tr.hooks, "dispatch.json"), data, 0o644))
	}
	for name, file := range tr.c.Bundle {
		copyFile(t, filepath.Join(files, file), filepath.Join(tr.hooks, name), 0o644)
	}
}

// applyOptions merges the case's option overrides into the entries named by the key (entry name or call).
func (tr *tree) applyOptions(doc map[string]any) {
	hooks, _ := doc["hooks"].([]any)
	for key, over := range tr.c.Options {
		hit := false
		for _, raw := range hooks {
			entry, ok := raw.(map[string]any)
			if !ok || (entry["name"] != key && entry["call"] != key) {
				continue
			}
			hit = true
			opts, _ := entry["options"].(map[string]any)
			if opts == nil {
				opts = map[string]any{}
			}
			for k, v := range over {
				opts[k] = v
			}
			entry["options"] = opts
		}
		if !hit {
			tr.t.Fatalf("options key %q names no entry of %s", key, tr.c.Dispatch)
		}
	}
}

// execMu keeps "text file busy" away: a fork that happens while another test holds an executable open for
// writing carries that descriptor until its exec, and exec of the file then fails with ETXTBSY. Writers of
// executables take the write lock, every process start the read lock (they run in parallel with each other).
var execMu sync.RWMutex

// writeExecutable writes a file that may be executed later.
func writeExecutable(path string, data []byte, mode os.FileMode) error {
	execMu.Lock()
	defer execMu.Unlock()
	return os.WriteFile(path, data, mode)
}

// start starts cmd under the read side of execMu.
func start(cmd *exec.Cmd) error {
	execMu.RLock()
	defer execMu.RUnlock()
	return cmd.Start()
}

func copyFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(src)
	must(t, err)
	must(t, os.MkdirAll(filepath.Dir(dst), 0o755))
	must(t, writeExecutable(dst, data, mode))
}

// copyProject copies fixtures/projects/<name> to @PROJECT@; a path part `dot-x` becomes `.x`.
func (tr *tree) copyProject(name string) {
	src := filepath.Join(tr.h.repo, "harnesses", "test", "fixtures", "projects", name)
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		parts := strings.Split(rel, string(filepath.Separator))
		for i, part := range parts {
			if strings.HasPrefix(part, "dot-") {
				parts[i] = "." + strings.TrimPrefix(part, "dot-")
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dst := filepath.Join(append([]string{tr.project}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, info.Mode().Perm())
	})
	must(tr.t, err)
}

// gitEnv is the isolated git environment (GIT_CEILING_DIRECTORIES the case folder, no global or system git config).
func (tr *tree) gitEnv() []string {
	return []string{"GIT_CEILING_DIRECTORIES=" + tr.root, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
}

func (tr *tree) runGit(args ...string) {
	tr.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, tr.h.git, args...)
	cmd.Dir = tr.project
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + tr.home, "GIT_AUTHOR_NAME=demo", "GIT_AUTHOR_EMAIL=demo@example.invalid",
		"GIT_COMMITTER_NAME=demo", "GIT_COMMITTER_EMAIL=demo@example.invalid"}, tr.gitEnv()...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := runBounded(ctx, cmd)
	mustNotTimeOut(tr.t, err, fmt.Sprintf("git %v", args))
	if err != nil {
		tr.t.Fatalf("git %v: %v\n%s", args, err, out.Bytes())
	}
}

func (tr *tree) initGit() {
	tr.runGit("init", "-q")
	tr.runGit("add", "-A")
	tr.runGit("-c", "user.name=demo", "-c", "user.email=demo@example.invalid", "commit", "-q", "-m", "fixture")
}

func (tr *tree) runSteps(steps []Step) {
	t := tr.t
	for i := range steps {
		s := &steps[i]
		if n := verbCount(s); n != 1 {
			t.Fatalf("step %d has %d verbs, wanted exactly one", i, n)
		}
		switch {
		case s.Write != nil:
			p := tr.path(*s.Write)
			text := tr.repl.Replace(s.Text)
			if s.PadTo > len(text) {
				text += strings.Repeat(" ", s.PadTo-len(text))
			}
			must(t, os.MkdirAll(filepath.Dir(p), 0o755))
			must(t, os.WriteFile(p, []byte(text), 0o644))
		case s.Mkdir != nil:
			must(t, os.MkdirAll(tr.path(*s.Mkdir), 0o755))
		case s.Symlink != nil:
			p := tr.path(*s.Symlink)
			must(t, os.MkdirAll(filepath.Dir(p), 0o755))
			must(t, os.Symlink(tr.repl.Replace(s.To), p))
		case s.Chmod != nil:
			mode, err := strconv.ParseUint(s.Mode, 8, 32)
			must(t, err)
			must(t, os.Chmod(tr.path(*s.Chmod), os.FileMode(mode)))
		case s.Touch != nil:
			p := tr.path(*s.Touch)
			if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
				must(t, os.MkdirAll(filepath.Dir(p), 0o755))
				must(t, os.WriteFile(p, nil, 0o644))
			}
			if s.Mtime != nil {
				ts := time.Unix(*s.Mtime, 0)
				must(t, os.Chtimes(p, ts, ts))
			}
		case s.Remove != nil:
			must(t, os.RemoveAll(tr.path(*s.Remove)))
		case s.Git != nil:
			args := make([]string, len(s.Git))
			for j, a := range s.Git {
				args[j] = tr.repl.Replace(a)
			}
			tr.runGit(args...)
		case s.Bin != nil:
			must(t, writeExecutable(filepath.Join(tr.bin, *s.Bin), []byte(tr.repl.Replace(s.Script)), 0o755))
		case s.Sh != nil:
			ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", tr.repl.Replace(*s.Sh))
			cmd.Dir = tr.project
			cmd.Env = tr.environment(&Call{})
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			err := runBounded(ctx, cmd)
			cancel()
			mustNotTimeOut(t, err, fmt.Sprintf("sh step %d", i))
			if err != nil {
				t.Fatalf("sh step %d: %v\n%s", i, err, out.Bytes())
			}
		case s.PathOnly != nil:
			dir := filepath.Join(tr.root, "pathonly")
			must(t, os.RemoveAll(dir))
			must(t, os.MkdirAll(dir, 0o755))
			for _, name := range *s.PathOnly {
				real, err := exec.LookPath(name)
				if err != nil {
					t.Fatalf("path_only: %s not on the runner's PATH", name)
				}
				must(t, os.Symlink(real, filepath.Join(dir, name)))
			}
			tr.pathOnly = dir
		default:
			t.Fatalf("step %d has no verb", i)
		}
	}
}

// stdin builds the bytes a call sends on stdin.
func (tr *tree) stdin(c *Call) []byte {
	t := tr.t
	if c.subcommand() == "setup" {
		return nil
	}
	if c.PayloadHex != nil {
		b, err := decodeHex(*c.PayloadHex)
		must(t, err)
		return b
	}
	if c.PayloadRaw != nil {
		return []byte(tr.repl.Replace(*c.PayloadRaw))
	}
	var obj map[string]any
	switch {
	case c.PayloadFile != "":
		raw, err := os.ReadFile(filepath.Join(tr.h.repo, "harnesses", "test", "fixtures", c.PayloadFile))
		must(t, err)
		v, err := decodeJSON([]byte(strings.ReplaceAll(string(raw), "/tmp/demo_app", tr.project)))
		must(t, err)
		obj, _ = v.(map[string]any)
	case c.Payload != nil:
		obj, _ = tr.expand(c.Payload).(map[string]any)
	default:
		t.Fatalf("call has no payload")
	}
	for k, v := range c.PayloadSet {
		setPath(obj, k, tr.expand(v))
	}
	for _, k := range c.PayloadUnset {
		unsetPath(obj, k)
	}
	if c.PayloadSize > 0 {
		obj["pad"] = ""
		b := marshal(t, obj)
		if len(b) > c.PayloadSize {
			t.Fatalf("payload_size %d is smaller than the payload (%d bytes)", c.PayloadSize, len(b))
		}
		obj["pad"] = strings.Repeat("x", c.PayloadSize-len(b))
	}
	b := marshal(t, obj)
	if c.PayloadSize > 0 && len(b) != c.PayloadSize {
		t.Fatalf("payload is %d bytes, wanted %d", len(b), c.PayloadSize)
	}
	return b
}

func decodeHex(s string) ([]byte, error) {
	s = strings.ReplaceAll(s, " ", "")
	if len(s)%2 != 0 {
		return nil, errors.New("odd hex length")
	}
	out := make([]byte, len(s)/2)
	for i := range out {
		v, err := strconv.ParseUint(s[2*i:2*i+2], 16, 8)
		if err != nil {
			return nil, err
		}
		out[i] = byte(v)
	}
	return out, nil
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	must(t, enc.Encode(v))
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func setPath(m map[string]any, dotted string, v any) {
	parts := strings.Split(dotted, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := m[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[p] = next
		}
		m = next
	}
	m[parts[len(parts)-1]] = v
}

func unsetPath(m map[string]any, dotted string) {
	parts := strings.Split(dotted, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := m[p].(map[string]any)
		if !ok {
			return
		}
		m = next
	}
	delete(m, parts[len(parts)-1])
}

// environment is the whole environment of one hook process: nothing of the caller's leaks in.
func (tr *tree) environment(c *Call) []string {
	path := tr.bin + ":/usr/bin:/bin"
	if tr.pathOnly != "" {
		path = tr.bin + ":" + tr.pathOnly
	}
	env := map[string]*string{}
	set := func(k, v string) { env[k] = &v }
	set("PATH", path)
	set("LC_ALL", "C.UTF-8")
	set("HOME", tr.home)
	set("XDG_STATE_HOME", tr.state)
	set("BUENZLI_CREDO_LOG", tr.log)
	if c.Harness == "codex" {
		set("PLUGIN_DATA", tr.data)
	} else {
		set("CLAUDE_PLUGIN_DATA", tr.data)
	}
	for _, kv := range tr.gitEnv() {
		k, v, _ := strings.Cut(kv, "=")
		set(k, v)
	}
	for _, layer := range []map[string]*string{tr.c.Env, c.Env} {
		for k, v := range layer {
			if v == nil {
				delete(env, k)
			} else {
				set(k, tr.repl.Replace(*v))
			}
		}
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+*v)
	}
	return out
}

func (tr *tree) command(ctx context.Context, c *Call) *exec.Cmd {
	bin := filepath.Join(tr.plugin, "bin", "buenzli-"+runtime.GOOS+"-"+runtime.GOARCH)
	if c.subcommand() == "setup" {
		args := []string{"setup"}
		for _, a := range c.Args {
			args = append(args, tr.repl.Replace(a))
		}
		return exec.CommandContext(ctx, bin, args...)
	}
	return exec.CommandContext(ctx, bin, c.subcommand(), c.Harness, c.Event)
}

// run executes one call and reads what it wrote to the log and the record since the last call.
func (tr *tree) run(c *Call) result {
	t := tr.t
	tr.runSteps(c.Steps)
	var before map[string]string
	if c.Expect.ProjectUnchanged {
		before = snapshotProject(t, tr.project)
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	cmd := tr.command(ctx, c)
	cmd.Dir = tr.project
	cmd.Env = tr.environment(c)
	cmd.Stdin = bytes.NewReader(tr.stdin(c))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	exit := 0
	started := time.Now()
	err := runBounded(ctx, cmd)
	mustNotTimeOut(t, err, fmt.Sprintf("call %s %s", c.Harness, c.Event))
	if m := c.Expect.ElapsedMaxMS; m != nil {
		if d := time.Since(started); d > time.Duration(*m)*time.Millisecond {
			t.Errorf("call took %v, want at most %d ms", d, *m)
		}
	}
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run %s %s: %v", c.Harness, c.Event, err)
		}
		exit = ee.ExitCode()
	}
	if c.Expect.ProjectUnchanged {
		after := snapshotProject(t, tr.project)
		for p, v := range before {
			if after[p] != v {
				t.Errorf("project file %s changed: %q -> %q", p, v, after[p])
			}
		}
		for p := range after {
			if _, ok := before[p]; !ok {
				t.Errorf("project file %s was created", p)
			}
		}
	}
	return result{stdout: stdout.String(), stderr: stderr.String(), exit: exit,
		log: readLines(t, tr.log, &tr.logOff), record: readLines(t, tr.record, &tr.recOff),
		instlog: readLines(t, tr.instructionsLog(), &tr.instOff)}
}

// instructionsLog is where the instruction log lands with the call environment (XDG_STATE_HOME is the
// state folder; a case that sets BUENZLI_INSTRUCTIONS_LOG checks it through `files` instead).
func (tr *tree) instructionsLog() string {
	return filepath.Join(tr.state, "agent-buenzli", "instructions.log")
}

func readLines(t *testing.T, path string, off *int64) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	must(t, err)
	defer f.Close()
	if _, err := f.Seek(*off, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(f)
	must(t, err)
	*off += int64(len(data))
	var out []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		v, err := decodeJSON([]byte(line))
		if err != nil {
			t.Errorf("%s: line is not JSON: %q", filepath.Base(path), line)
			continue
		}
		obj, ok := v.(map[string]any)
		if !ok {
			t.Errorf("%s: line is not an object: %q", filepath.Base(path), line)
			continue
		}
		out = append(out, obj)
	}
	return out
}

func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		fx, e1 := strconv.ParseFloat(string(x), 64)
		fy, e2 := strconv.ParseFloat(string(y), 64)
		return e1 == nil && e2 == nil && fx == fy
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !jsonEqual(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

// subset: every key of an expected object is in the actual one with a matching value, arrays match
// element by element and in length. With emptyExact an empty expected object matches only an empty one.
func subset(exp, act any, emptyExact bool) bool {
	switch x := exp.(type) {
	case map[string]any:
		y, ok := act.(map[string]any)
		if !ok {
			return false
		}
		if emptyExact && len(x) == 0 {
			return len(y) == 0
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !subset(v, w, emptyExact) {
				return false
			}
		}
		return true
	case []any:
		y, ok := act.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !subset(x[i], y[i], emptyExact) {
				return false
			}
		}
		return true
	}
	return jsonEqual(exp, act)
}

// logMatches: the listed keys match; the `error` key only has to be present (it holds an errkind
// kind, which the cases written against 0.4.0 name by their Python exception names).
func logMatches(exp, act map[string]any) bool {
	for k, v := range exp {
		w, ok := act[k]
		if !ok {
			return false
		}
		if k == "error" {
			continue
		}
		if k == "version" { // the binary's version (VERSION): present and a non-empty string, any value
			if s, isStr := w.(string); !isStr || s == "" {
				return false
			}
			continue
		}
		if !subset(v, w, false) {
			return false
		}
	}
	return true
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// codexTopKeys are the top-level keys this runner accepts in a Codex hook output. Only
// hookSpecificOutput.additionalContext is a pinned fact (harnesses/codex/README.md, C1); the other keys
// are the common output fields of the Codex hooks page and are not pinned there.
var codexTopKeys = map[string]bool{"continue": true, "stopReason": true, "suppressOutput": true,
	"systemMessage": true, "decision": true, "reason": true, "hookSpecificOutput": true}

// codexStdoutError is "" when stdout is empty or one JSON object of the Codex hook output shape
// for the neutral event (hookSpecificOutput holds only hookEventName, the harness event name,
// and additionalContext), else why it is not.
func codexStdoutError(event, stdout string) string {
	if stdout == "" {
		return ""
	}
	dec := json.NewDecoder(strings.NewReader(stdout))
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return fmt.Sprintf("codex stdout is not a JSON object: %q", stdout)
	}
	if rest := stdout[dec.InputOffset():]; rest != "\n" {
		return fmt.Sprintf("codex stdout has %q after the JSON object", rest)
	}
	for k := range obj {
		if !codexTopKeys[k] {
			return fmt.Sprintf("codex stdout key %q is not a Codex hook output key", k)
		}
	}
	hso, present := obj["hookSpecificOutput"]
	if !present {
		return ""
	}
	m, ok := hso.(map[string]any)
	if !ok {
		return "codex hookSpecificOutput is not an object"
	}
	for k := range m {
		if k != "hookEventName" && k != "additionalContext" {
			return fmt.Sprintf("codex hookSpecificOutput key %q is unexpected", k)
		}
	}
	he, _ := model.HarnessEventOf(model.EventKind(event), model.Codex)
	want := he.Name
	if got, _ := m["hookEventName"].(string); want == "" || got != want {
		return fmt.Sprintf("codex hookEventName %q, want %q", got, want)
	}
	return ""
}

func (tr *tree) check(c *Call, r result) {
	t := tr.t
	e := &c.Expect
	dump := func() string {
		return fmt.Sprintf("exit=%d\nstdout=%q\nstderr=%q\nlog=%v\nrecord=%v", r.exit, r.stdout, r.stderr, r.log, r.record)
	}
	wantExit := 0
	if e.Exit != nil {
		wantExit = *e.Exit
	}
	if r.exit != wantExit {
		t.Errorf("%s %s: exit %d, want %d\n%s", c.Harness, c.Event, r.exit, wantExit, dump())
	}
	if c.Harness == "codex" && c.subcommand() == "hook" {
		// Codex reads any other stdout as plain text or a failed hook
		if msg := codexStdoutError(c.Event, r.stdout); msg != "" {
			t.Errorf("%s %s: %s\n%s", c.Harness, c.Event, msg, dump())
		}
	}
	var response map[string]any
	parse := func() bool {
		if response != nil {
			return true
		}
		dec := json.NewDecoder(strings.NewReader(r.stdout))
		dec.UseNumber()
		var obj map[string]any
		if err := dec.Decode(&obj); err != nil {
			t.Errorf("%s %s: stdout is not one JSON object: %q", c.Harness, c.Event, r.stdout)
			return false
		}
		if rest := r.stdout[dec.InputOffset():]; rest != "\n" {
			t.Errorf("%s %s: stdout has %q after the JSON object", c.Harness, c.Event, rest)
			return false
		}
		response = obj
		return true
	}
	switch {
	case e.Stdout != nil:
		var s string
		if json.Unmarshal(e.Stdout, &s) == nil {
			if s != "" {
				t.Errorf("stdout: a string expectation must be empty, got %q", s)
			}
			if r.stdout != "" {
				t.Errorf("%s %s: stdout %q, want empty\n%s", c.Harness, c.Event, r.stdout, dump())
			}
		} else if parse() {
			want, err := decodeJSON(e.Stdout)
			must(t, err)
			if !jsonEqual(tr.expand(want), response) {
				t.Errorf("%s %s: stdout %v, want %v", c.Harness, c.Event, response, tr.expand(want))
			}
		}
	case e.StdoutText != nil:
		tr.checkStdoutText(c, r)
	case e.Context == nil && !e.StdoutIsResponse:
		if r.stdout != "" {
			t.Errorf("%s %s: stdout %q, want empty\n%s", c.Harness, c.Event, r.stdout, dump())
		}
	}
	if e.StdoutIsResponse && r.stdout != "" {
		parse()
	}
	if e.Context != nil && parse() {
		tr.checkContext(c, response)
	}
	if e.Stderr != nil {
		if e.Stderr.Empty && r.stderr != "" {
			t.Errorf("%s %s: stderr %q, want empty", c.Harness, c.Event, r.stderr)
		}
		if e.Stderr.Equals != nil && r.stderr != tr.repl.Replace(*e.Stderr.Equals) {
			t.Errorf("%s %s: stderr %q, want %q", c.Harness, c.Event, r.stderr, tr.repl.Replace(*e.Stderr.Equals))
		}
		for _, want := range e.Stderr.Contains {
			if !strings.Contains(r.stderr, tr.repl.Replace(want)) {
				t.Errorf("%s %s: stderr %q lacks %q", c.Harness, c.Event, r.stderr, want)
			}
		}
	}
	tr.checkLog(c, r)
	tr.checkRecord(c, r)
	tr.checkInstructionsLog(c, r)
	tr.checkFiles(c)
}

// subcommand is the buenzli subcommand of a call ("hook" by default).
func (c *Call) subcommand() string {
	if c.Subcommand == "" {
		return "hook"
	}
	return c.Subcommand
}

// checkStdoutText: stdout is plain text holding every `contains` string, none of `not_contains`,
// and the `in_order` strings in that order.
func (tr *tree) checkStdoutText(c *Call, r result) {
	t := tr.t
	x := c.Expect.StdoutText
	for _, s := range x.Contains {
		if !strings.Contains(r.stdout, tr.repl.Replace(s)) {
			t.Errorf("%s %s: stdout lacks %q:\n%s", c.Harness, c.Event, tr.repl.Replace(s), r.stdout)
		}
	}
	for _, s := range x.NotContains {
		if strings.Contains(r.stdout, tr.repl.Replace(s)) {
			t.Errorf("%s %s: stdout has %q:\n%s", c.Harness, c.Event, tr.repl.Replace(s), r.stdout)
		}
	}
	rest := r.stdout
	for _, s := range x.InOrder {
		s = tr.repl.Replace(s)
		i := strings.Index(rest, s)
		if i < 0 {
			t.Errorf("%s %s: stdout lacks %q after the lines before it:\n%s", c.Harness, c.Event, s, r.stdout)
			return
		}
		rest = rest[i+len(s):]
	}
}

// snapshotProject is every file of dir outside .git as name -> mode, size and content hash, for the
// `project_unchanged` expectation.
func snapshotProject(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		sum := ""
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum = fmt.Sprintf("%x", sha256.Sum256(data))
		}
		out[p] = fmt.Sprintf("%v %d %s", info.Mode(), info.Size(), sum)
		return nil
	}))
	return out
}

func (tr *tree) checkContext(c *Call, response map[string]any) {
	t := tr.t
	x := c.Expect.Context
	out, ok := response["hookSpecificOutput"].(map[string]any)
	if len(response) != 1 || !ok || len(out) != 2 {
		t.Errorf("%s %s: response shape is not {hookSpecificOutput: {hookEventName, additionalContext}}: %v", c.Harness, c.Event, response)
		return
	}
	if out["hookEventName"] != x.Event {
		t.Errorf("%s %s: hookEventName %v, want %s", c.Harness, c.Event, out["hookEventName"], x.Event)
	}
	text, ok := out["additionalContext"].(string)
	if !ok {
		t.Errorf("%s %s: additionalContext is not a string", c.Harness, c.Event)
		return
	}
	if x.Equals != nil && text != tr.repl.Replace(*x.Equals) {
		t.Errorf("%s %s: additionalContext %q, want %q", c.Harness, c.Event, text, tr.repl.Replace(*x.Equals))
	}
	for _, s := range x.Contains {
		if !strings.Contains(text, tr.repl.Replace(s)) {
			t.Errorf("%s %s: additionalContext lacks %q:\n%s", c.Harness, c.Event, s, text)
		}
	}
	for _, s := range x.NotContains {
		if strings.Contains(text, tr.repl.Replace(s)) {
			t.Errorf("%s %s: additionalContext has %q", c.Harness, c.Event, s)
		}
	}
	if x.EveryLineMatch != "" {
		re, err := regexp.Compile(x.EveryLineMatch)
		if err != nil {
			t.Fatalf("every_line_matches: %v", err)
		}
		for _, line := range strings.Split(text, "\n") {
			if !re.MatchString(line) {
				t.Errorf("%s %s: line does not match %s: %q", c.Harness, c.Event, x.EveryLineMatch, line)
			}
		}
	}
	lens := []struct {
		name   string
		want   *int
		got    int
		maxium bool
	}{
		{"length_max_utf16", x.LengthMaxUTF16, utf16Len(text), true},
		{"length_max_bytes", x.LengthMaxBytes, len(text), true},
		{"length_utf16", x.LengthUTF16, utf16Len(text), false},
		{"length_bytes", x.LengthBytes, len(text), false},
	}
	if x.LengthMinBytes != nil && len(text) < *x.LengthMinBytes {
		t.Errorf("%s %s: length_bytes is %d, expected at least %d", c.Harness, c.Event, len(text), *x.LengthMinBytes)
	}
	for _, l := range lens {
		t.Run(l.name, func(t *testing.T) {
			if l.want == nil {
				return
			}
			if (l.maxium && l.got > *l.want) || (!l.maxium && l.got != *l.want) {
				t.Errorf("%s %s: %s is %d, expected %d", c.Harness, c.Event, l.name, l.got, *l.want)
			}
		})
	}
}

func (tr *tree) checkLog(c *Call, r result) {
	t := tr.t
	next := 0
	for _, raw := range c.Expect.Log {
		want := tr.expand(raw).(map[string]any)
		found := false
		for ; next < len(r.log); next++ {
			if logMatches(want, r.log[next]) {
				found = true
				next++
				break
			}
		}
		if !found {
			t.Errorf("%s %s: log lacks (in order) %v\nlog=%v", c.Harness, c.Event, want, r.log)
		}
	}
	for _, raw := range c.Expect.LogAbsent {
		want := tr.expand(raw).(map[string]any)
		for _, line := range r.log {
			if logMatches(want, line) {
				t.Errorf("%s %s: log has %v: %v", c.Harness, c.Event, want, line)
			}
		}
	}
}

func (tr *tree) checkRecord(c *Call, r result) {
	t := tr.t
	if c.Expect.Record == nil {
		return
	}
	v, err := decodeJSON(c.Expect.Record)
	must(t, err)
	v = tr.expand(v)
	var want []any
	switch x := v.(type) {
	case map[string]any:
		want = []any{x}
	case []any:
		want = x
	default:
		t.Fatalf("record expectation is neither an object nor a list")
	}
	if len(want) != len(r.record) {
		t.Errorf("%s %s: %d record lines, want %d: %v", c.Harness, c.Event, len(r.record), len(want), r.record)
		return
	}
	for i := range want {
		if !subset(want[i], r.record[i], true) {
			t.Errorf("%s %s: record line %d is %v, want (subset) %v", c.Harness, c.Event, i, r.record[i], want[i])
		}
	}
}

// checkInstructionsLog: the lines this call appended to the instruction log, exactly that many in
// order, each a subset match (the `version` key as in `log`: present, any value).
func (tr *tree) checkInstructionsLog(c *Call, r result) {
	t := tr.t
	if c.Expect.InstructionsLog == nil {
		return
	}
	v, err := decodeJSON(c.Expect.InstructionsLog)
	must(t, err)
	want, ok := tr.expand(v).([]any)
	if !ok {
		t.Fatalf("instructions_log expectation is not a list")
	}
	if len(want) != len(r.instlog) {
		t.Errorf("%s %s: %d instruction log lines, want %d: %v", c.Harness, c.Event, len(r.instlog), len(want), r.instlog)
		return
	}
	for i := range want {
		wm, isMap := want[i].(map[string]any)
		if !isMap || !logMatches(wm, r.instlog[i]) {
			t.Errorf("%s %s: instruction log line %d is %v, want (subset) %v", c.Harness, c.Event, i, r.instlog[i], want[i])
		}
	}
}

func (tr *tree) checkFiles(c *Call) {
	t := tr.t
	for name, raw := range c.Expect.Files {
		p := tr.path(name)
		data, err := os.ReadFile(p)
		exists := err == nil
		var s string
		if json.Unmarshal(raw, &s) == nil {
			switch s {
			case "exists":
				if _, err := os.Lstat(p); err != nil {
					t.Errorf("file %s does not exist", name)
				}
			case "absent":
				if _, err := os.Lstat(p); err == nil {
					t.Errorf("file %s exists", name)
				}
			default:
				if !exists || string(data) != tr.repl.Replace(s) {
					t.Errorf("file %s is %q, want %q", name, data, s)
				}
			}
			continue
		}
		var wrap struct {
			JSON json.RawMessage `json:"json"`
		}
		must(t, json.Unmarshal(raw, &wrap))
		want, err := decodeJSON(wrap.JSON)
		must(t, err)
		got, gerr := decodeJSON(data)
		want = anyVersion(want, got)
		if !exists || gerr != nil || !jsonEqual(tr.expand(want), got) {
			t.Errorf("file %s is %q, want JSON %v", name, data, want)
		}
	}
}

// anyVersion: a top-level `"version": "<any>"` in an expected JSON file matches any non-empty string
// version of the logged object (the binary's VERSION); it returns want with the key set to got's value
// when that holds, and unchanged (so the comparison fails) otherwise.
func anyVersion(want, got any) any {
	w, ok := want.(map[string]any)
	g, gok := got.(map[string]any)
	if !ok || !gok || w["version"] != "<any>" {
		return want
	}
	if v, isStr := g["version"].(string); isStr && v != "" {
		out := make(map[string]any, len(w))
		for k, x := range w {
			out[k] = x
		}
		out["version"] = v
		return out
	}
	return want
}

// verbCount is the number of verb keys a step sets (the format allows exactly one).
func verbCount(s *Step) int {
	n := 0
	for _, set := range []bool{s.Write != nil, s.Mkdir != nil, s.Symlink != nil, s.Chmod != nil, s.Touch != nil,
		s.Remove != nil, s.Git != nil, s.Bin != nil, s.PathOnly != nil, s.Sh != nil} {
		if set {
			n++
		}
	}
	return n
}

// TestCodexStdoutShape pins the check every Codex call goes through: Codex reads any stdout
// other than the shapes of its event as plain text or a failed hook.
func TestCodexStdoutShape(t *testing.T) {
	ok := []struct{ event, out string }{
		{"post_shell", ""},
		{"session_start", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"x"}}` + "\n"},
		{"post_edit", `{"continue":true,"systemMessage":"m"}` + "\n"},
	}
	bad := []struct{ event, out string }{
		{"post_shell", "plain text\n"},
		{"post_shell", `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"x"}}` + "\n"},
		{"session_start", `{"hookSpecificOutput":{"hookEventName":"SessionStart","extra":1}}` + "\n"},
		{"session_start", `{"bogus":1}` + "\n"},
		{"session_start", `{"continue":true}{"continue":true}` + "\n"},
		{"session_start", `[]` + "\n"},
	}
	for _, c := range ok {
		t.Run(fmt.Sprintf("ok %s %q", c.event, c.out), func(t *testing.T) {
			if err := codexStdoutError(c.event, c.out); err != "" {
				t.Errorf("%s %q: %s", c.event, c.out, err)
			}
		})
	}
	for _, c := range bad {
		t.Run(fmt.Sprintf("bad %s %q", c.event, c.out), func(t *testing.T) {
			if codexStdoutError(c.event, c.out) == "" {
				t.Errorf("%s %q: accepted", c.event, c.out)
			}
		})
	}
}
