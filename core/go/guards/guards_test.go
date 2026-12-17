// Package guards holds repo-wide tests of the Go tree's structure: the layering (core never imports
// a stack, not even in a test) and one guard per bug class the 0.5.0 code review found, so a new
// site of a fixed class fails here instead of waiting for the next review. It has no non-test code.
package guards

import (
	"bufio"
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// repoRoot is the module root (three folders up from core/go/guards).
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func modulePath(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^module\s+(\S+)`).FindSubmatch(data)
	if m == nil {
		t.Fatal("no module line in go.mod")
	}
	return string(m[1])
}

func goList(t *testing.T, root string, env []string, args ...string) []string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, append([]string{"list"}, args...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %v: %v\n%s", args, err, errb.String())
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

// TestCoreImportsNoStack: no package under core/ (core/go and core/templates) except the binary's
// wiring package cmd/buenzli imports a package under stacks/, in its code or in its tests (the
// Deps of `go list -test`, test variants included), with and without the goldentest tag, and for
// Windows too (its build-tagged files). It exists because the spec-check reference test once imported three Elixir
// packages.
func TestCoreImportsNoStack(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	root := repoRoot(t)
	mod := modulePath(t, root)
	wiring := mod + "/core/go/cmd/buenzli"
	for _, pass := range []struct {
		tags string
		env  []string
	}{{"", nil}, {"goldentest", nil}, {"", []string{"GOOS=windows"}}, {"goldentest", []string{"GOOS=windows"}}} {
		lines := goList(t, root, pass.env, "-tags", pass.tags, "-test", "-f", "{{.ImportPath}}|{{join .Deps \" \"}}", "./core/...")
		checked := 0
		for _, line := range lines {
			pkg, deps, _ := strings.Cut(line, "|")
			base, _, _ := strings.Cut(pkg, " ") // "x [x.test]" is x's test variant
			if strings.TrimSuffix(base, ".test") == wiring {
				continue
			}
			checked++
			for _, dep := range strings.Fields(deps) {
				if strings.HasPrefix(dep, mod+"/stacks/") {
					t.Errorf("tags %q %v: %s imports %s (core never imports a stack)", pass.tags, pass.env, pkg, dep)
				}
			}
		}
		if checked < 40 {
			t.Fatalf("tags %q %v: only %d core packages listed", pass.tags, pass.env, checked)
		}
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, mod+"/core/templates|") }) {
			t.Fatalf("tags %q %v: core/templates not listed", pass.tags, pass.env)
		}
	}
}

// goFiles are the .go files under the given repo folders, as slash paths relative to root; tests
// says whether _test.go files are included.
func goFiles(t *testing.T, root string, tests bool, dirs ...string) []string {
	t.Helper()
	var out []string
	for _, d := range dirs {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(d)), func(p string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() && e.Name() == "testdata" {
				return filepath.SkipDir
			}
			if e.IsDir() || !strings.HasSuffix(p, ".go") || (!tests && strings.HasSuffix(p, "_test.go")) {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// hits are "file:line" of every line of files matching re that is not a comment line.
func hits(t *testing.T, root string, files []string, re *regexp.Regexp) []string {
	t.Helper()
	var out []string
	for _, rel := range files {
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for n := 1; sc.Scan(); n++ {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "//") && re.MatchString(line) {
				out = append(out, rel+":"+strconv.Itoa(n))
			}
		}
		f.Close()
	}
	return out
}

// only fails on hits outside allowed (each file allowed with its reason).
func only(t *testing.T, class string, got []string, allowed map[string]string) {
	t.Helper()
	for _, h := range got {
		file := h[:strings.LastIndexByte(h, ':')]
		if _, ok := allowed[file]; !ok {
			t.Errorf("%s: %s (%s)", class, h, "use the shared helper")
		}
	}
	for file := range allowed {
		if !slices.ContainsFunc(got, func(h string) bool { return strings.HasPrefix(h, file+":") }) {
			t.Errorf("%s: allowed file %s has no site any more; drop it from the list", class, file)
		}
	}
}

var shipped = []string{"core/go", "stacks"}

// TestNoGlobOverAPath: a folder is listed with fileio.List or fs.Glob under os.DirFS, never
// filepath.Glob over a path that may hold glob syntax; the golden runner included.
func TestNoGlobOverAPath(t *testing.T) {
	root := repoRoot(t)
	files := append(goFiles(t, root, false, shipped...), goFiles(t, root, true, "harnesses/golden")...)
	only(t, "filepath.Glob", hits(t, root, files, regexp.MustCompile(`filepath\.Glob\(`)), nil)
}

// TestProjectFilesReadThroughFileio: a file is opened through core/go/fileio (non-blocking, regular
// files only, capped); the listed sites open something else.
func TestProjectFilesReadThroughFileio(t *testing.T) {
	root := repoRoot(t)
	got := hits(t, root, goFiles(t, root, false, shipped...), regexp.MustCompile(`os\.(ReadFile|Open|OpenFile)\(|fs\.ReadFile\(|ioutil\.`))
	only(t, "file open", got, map[string]string{
		"core/go/fileio/fileio.go":            "the helper itself",
		"core/go/docs/scan.go":                "opens a folder to list it",
		"core/go/docs/cli.go":                 "fs.ReadFile of the embedded templates, not a project file",
		"core/go/fetchrules/fetch.go":         "opens the archive git just wrote into a private temp folder; creates a stamp exclusively",
		"core/go/fetchrules/write.go":         "creates the temp file of an atomic write (O_EXCL)",
		"core/go/fetchrules/init.go":          "creates buenzli.toml exclusively (O_EXCL), never reads",
		"core/go/hooklog/hooklog.go":          "appends to the hook log (0600), never reads",
		"core/go/instlog/instlog.go":          "appends to the instruction log (0600), never reads",
		"core/go/internal/fakegit/fakegit.go": "test helper (the fake git's log and the copied binary)",
		"core/go/testhooks/testhooks.go":      "goldentest-only hook of the golden cases (its own log)",
		"core/go/projlock/lock_unix.go":       "creates a lock file (the Credo hook's in _build, the Go hook's and the reported set's in the data folder), never reads",
		"core/go/projlock/lock_windows.go":    "creates a lock file exclusively (the Credo hook's in _build, the Go hook's and the reported set's in the data folder), never reads",
		"core/go/projlock/projlock.go":        "appends to and drains the pending queue under its guard (append, truncate in place)",
	})
}

// badMode: the call has nargs arguments and its mode argument (index idx) is a literal without any
// bit of mask; anything else (another argument count, a mode the guard cannot read) is a hit for a
// non-literal and no hit for a wrong argument count.
func badMode(call *ast.CallExpr, nargs, idx int, mask int64) bool {
	if len(call.Args) != nargs {
		return false
	}
	lit, ok := call.Args[idx].(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return true
	}
	mode, err := strconv.ParseInt(lit.Value, 0, 32)
	return err != nil || mode&mask != 0
}

// modeHit is one call createModeHits found: pos is "file:line", site "file#function#call" (the
// enclosing function, Recv.Name for a method, "" outside a function; the call as written).
type modeHit struct{ pos, site string }

// createModes are "file:line" of every call createModeHits finds.
func createModes(t *testing.T, root string, files []string) []string {
	t.Helper()
	var out []string
	for _, h := range createModeHits(t, root, files) {
		out = append(out, h.pos)
	}
	return out
}

// createModeHits are the calls that create a file with a mode giving the group or others any bit:
// os.OpenFile and os.WriteFile with such a literal mode (0644, 0o644, 0o664, 0o666 alike),
// os.Create (always 0666), and either of the first two with a mode that is no integer literal (the
// guard cannot read it); and os.Mkdir, os.MkdirAll and os.Chmod with a group or other write bit or
// a mode it cannot read. It walks the syntax tree, so a call over several lines and a comment are
// read as Go reads them.
func createModeHits(t *testing.T, root string, files []string) []modeHit {
	t.Helper()
	var out []modeHit
	fset := token.NewFileSet()
	for _, rel := range files {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		visit := func(fn string) func(ast.Node) bool {
			return func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "os" {
					return true
				}
				hit := false
				switch sel.Sel.Name {
				case "Create":
					hit = true
				case "OpenFile", "WriteFile":
					hit = badMode(call, 3, 2, 0o077)
				case "Mkdir", "MkdirAll", "Chmod":
					// A folder or a changed mode may be readable and enterable by others (0o755), so
					// only a group or other write bit is a hit.
					hit = badMode(call, 2, 1, 0o022)
				}
				if hit {
					text := string(src[fset.Position(call.Pos()).Offset:fset.Position(call.End()).Offset])
					out = append(out, modeHit{
						pos:  rel + ":" + strconv.Itoa(fset.Position(call.Pos()).Line),
						site: rel + "#" + fn + "#" + text,
					})
				}
				return true
			}
		}
		for _, decl := range f.Decls {
			ast.Inspect(decl, visit(declName(decl)))
		}
	}
	return out
}

// declName is the name a site entry gives a top-level declaration: "f" for a function, "T.f" for a
// method of T or *T, "" for anything else (a var block).
func declName(decl ast.Decl) string {
	d, ok := decl.(*ast.FuncDecl)
	if !ok {
		return ""
	}
	fn := d.Name.Name
	if d.Recv != nil && len(d.Recv.List) == 1 {
		typ := d.Recv.List[0].Type
		if star, ok := typ.(*ast.StarExpr); ok {
			typ = star.X
		}
		if id, ok := typ.(*ast.Ident); ok {
			fn = id.Name + "." + fn
		}
	}
	return fn
}

// outsideSites splits hits by the site entries ("file#function#call", each with its reason): rest
// are the positions of the hits no entry names, unused the entries no hit matched (sorted).
func outsideSites(hits []modeHit, sites map[string]string) (rest, unused []string) {
	used := map[string]bool{}
	for _, h := range hits {
		if _, ok := sites[h.site]; ok {
			used[h.site] = true
			continue
		}
		rest = append(rest, h.pos)
	}
	for site := range sites {
		if !used[site] {
			unused = append(unused, site)
		}
	}
	slices.Sort(unused)
	return rest, unused
}

// TestCreatedFilesArePrivate: a log or state file this binary creates is 0600; a create with a group- or world-readable mode is only for the listed files.
func TestCreatedFilesArePrivate(t *testing.T) {
	root := repoRoot(t)
	class := "a file created with group or other bits, or a folder made or a mode changed with a group or other write bit"
	// Site entries allow one call (file#function#call), so another call in these files that write
	// private state is still checked.
	rest, unused := outsideSites(createModeHits(t, root, goFiles(t, root, false, shipped...)), map[string]string{
		"core/go/pathrules/pathrules.go#State.write#os.MkdirAll(filepath.Dir(folder), 0o777)":            "the parent of the private state folder: the umask decides",
		"core/go/shell/shell.go#write#os.MkdirAll(filepath.Dir(folder), 0o777)":                          "the parent of the private state folder: the umask decides",
		"stacks/elixir/hooks/credochanged/queue.go#hook.lock#os.MkdirAll(filepath.Dir(lockPath), 0o777)": "the project's _build: the umask decides",
	})
	for _, site := range unused {
		t.Errorf("%s: allowed site %s has no call any more; drop it from the list", class, site)
	}
	only(t, class, rest, map[string]string{
		"core/go/fetchrules/fetch.go":         "the cache stamp (a tree hash, no secret) in the 0o777 cache folder: the umask decides",
		"core/go/fetchrules/write.go":         "rule files are project files: the umask decides, as for any file the project commits",
		"core/go/fetchrules/init.go":          "buenzli.toml is a project file the team commits",
		"core/go/internal/fakegit/fakegit.go": "test helper (the fake git's log)",
		"core/go/testhooks/testhooks.go":      "goldentest-only hook of the golden cases",
		"core/go/projlock/lock_unix.go":       "a lock file (the Credo hook's in _build, the Go hook's and the reported set's in the data folder); holds no data",
		"core/go/projlock/lock_windows.go":    "a lock file (the Credo hook's in _build, the Go hook's and the reported set's in the data folder); holds no data",
	})
}

// The AST walk reads what the line regex it replaced missed (M3): a call over several lines, a
// legacy octal 0644, os.WriteFile, os.Create and a mode that is no literal; 0o600 and 0 pass.
func TestCreateModesReadsTheSyntaxTree(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\nimport \"os\"\n\nfunc f(p string, m os.FileMode) {\n" +
		"\tos.OpenFile(p,\n\t\tos.O_CREATE|os.O_WRONLY,\n\t\t0o644)\n" + // line 6
		"\tos.OpenFile(p, os.O_CREATE, 0644)\n" + // 9
		"\tos.WriteFile(p, nil, 0o664)\n" + // 10
		"\tos.Create(p)\n" + // 11
		"\tos.WriteFile(p, nil, m)\n" + // 12
		"\tos.OpenFile(p, os.O_CREATE, 0o600)\n" +
		"\tos.OpenFile(p, os.O_RDONLY, 0)\n" +
		"\t// os.Create(p) in a comment\n" +
		"\tos.WriteFile(p, nil, 0o666)\n" + // 16
		"}\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got := createModes(t, dir, []string{"x.go"})
	want := []string{"x.go:6", "x.go:9", "x.go:10", "x.go:11", "x.go:12", "x.go:16"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A site entry (file, enclosing function and the exact call) allows that one call: another call in
// the same file, the same call in another function, or the same function with another mode is
// still a hit, and a site entry without its call any more is reported.
func TestCreateModeSitesAllowOneCall(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\nimport (\n\t\"os\"\n\t\"path/filepath\"\n)\n\n" +
		"func f(folder string) {\n" +
		"\tos.MkdirAll(filepath.Dir(folder), 0o777)\n" + // 9: the allowed site
		"\tos.Chmod(folder, 0o666)\n" + // 10
		"\tos.MkdirAll(folder, 0o777)\n" + // 11
		"}\n\n" +
		"func g(folder string) {\n" +
		"\tos.MkdirAll(filepath.Dir(folder), 0o777)\n" + // 15: same call, other function
		"}\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	hits := createModeHits(t, dir, []string{"x.go"})
	rest, unused := outsideSites(hits, map[string]string{
		"x.go#f#os.MkdirAll(filepath.Dir(folder), 0o777)": "the one allowed call",
		"x.go#h#os.MkdirAll(filepath.Dir(folder), 0o777)": "a function that has no such call",
	})
	if want := []string{"x.go:10", "x.go:11", "x.go:15"}; !slices.Equal(rest, want) {
		t.Errorf("hits outside the sites %v, want %v", rest, want)
	}
	if want := []string{"x.go#h#os.MkdirAll(filepath.Dir(folder), 0o777)"}; !slices.Equal(unused, want) {
		t.Errorf("unused sites %v, want %v", unused, want)
	}
}

// Directory modes: os.Mkdir, os.MkdirAll and os.Chmod (mode at index 1) are flagged for a mode
// with a group or other write bit or a mode that is no literal; 0o755 and 0o750 (a folder others
// may read and enter) and 0o644 pass.
func TestCreateModesReadsDirectoryCalls(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\nimport \"os\"\n\nfunc f(p string, m os.FileMode) {\n" +
		"\tos.Mkdir(p, 0o777)\n" + // 6
		"\tos.MkdirAll(p, 0o777)\n" + // 7
		"\tos.Chmod(p, 0o666)\n" + // 8
		"\tos.Mkdir(p, 0o755)\n" +
		"\tos.MkdirAll(p, 0o750)\n" +
		"\tos.Chmod(p, 0o644)\n" +
		"\tos.MkdirAll(p, m)\n" + // 12
		"}\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got := createModes(t, dir, []string{"x.go"})
	want := []string{"x.go:6", "x.go:7", "x.go:8", "x.go:12"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestOneFrontMatterReader: a front matter delimiter is read only by core/go/mdscan.
func TestOneFrontMatterReader(t *testing.T) {
	root := repoRoot(t)
	only(t, `a line compared to "---"`, hits(t, root, goFiles(t, root, false, shipped...), regexp.MustCompile(`"---"`)), map[string]string{
		"core/go/mdscan/mdscan.go": "the reader itself",
	})
}

// TestRenameThroughReplace: a state or rule file is replaced with internal/replace.File, which
// retries a transient Windows lock.
func TestRenameThroughReplace(t *testing.T) {
	root := repoRoot(t)
	got := hits(t, root, goFiles(t, root, false, shipped...), regexp.MustCompile(`os\.Rename\(`))
	only(t, "os.Rename", got, map[string]string{
		"core/go/internal/replace/posix.go":   "the helper itself",
		"core/go/internal/replace/windows.go": "the helper itself",
	})
}

// TestEverySubprocessIsBounded: a subprocess runs under a context (a timeout, a kill and WaitDelay:
// project.RunGitEnv, credochanged's confine, the golden runner's runBounded); exec.Command without
// one is only for the listed helpers, and exec.CommandContext only in the files that add the kill
// and WaitDelay.
func TestEverySubprocessIsBounded(t *testing.T) {
	root := repoRoot(t)
	files := append(goFiles(t, root, false, shipped...), goFiles(t, root, true, "harnesses/golden")...)
	only(t, "exec.Command", hits(t, root, files, regexp.MustCompile(`exec\.Command\(`)), map[string]string{
		"core/go/internal/fakegit/fakegit.go":  "test helper: the fake git itself",
		"core/go/testhooks/testhooks.go":       "goldentest-only hook of the golden cases",
		"core/go/proctree/proctree_windows.go": "taskkill of a timed-out tree",
	})
	only(t, "exec.CommandContext", hits(t, root, files, regexp.MustCompile(`exec\.CommandContext\(`)), map[string]string{
		"core/go/project/project.go":                 "RunGitEnv: the one Git runner (Unix: the git process killed; Windows: the tree; WaitDelay)",
		"stacks/elixir/hooks/credochanged/runner.go": "the Mise probe and Credo run, both confined (Unix: the process killed; Windows: the tree; WaitDelay)",
		"stacks/go/hooks/vetchanged/run.go":          "go env, go list, gofmt and go vet under the hook's 30 s deadline (proctree.Confine: the process group killed; WaitDelay)",
		"stacks/go/hooks/staticcheckcommit/tool.go":  "staticcheck under the hook's 30 s budget (proctree.Confine: the process group killed; WaitDelay)",
		"harnesses/golden/runner_test.go":            "the golden runner's steps, through runBounded (process group, WaitDelay)",
		"harnesses/golden/golden_test.go":            "the one binary build under a 10-minute context, and one go env under a 1-minute one",
		"harnesses/golden/proc_unix_test.go":         "the test of runBounded's group kill",
	})
}

// rootContextSites are the calls of context.Background and context.TODO in files, each as
// "file:line" (pos) and "file#function" (site; declName). It walks the syntax tree, so a comment is
// no hit.
func rootContextSites(t *testing.T, root string, files []string) []modeHit {
	t.Helper()
	var out []modeHit
	fset := token.NewFileSet()
	for _, rel := range files {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, rel, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn := declName(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || (sel.Sel.Name != "Background" && sel.Sel.Name != "TODO") {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "context" {
					out = append(out, modeHit{pos: rel + ":" + strconv.Itoa(fset.Position(call.Pos()).Line), site: rel + "#" + fn})
				}
				return true
			})
		}
	}
	return out
}

// TestRootContextOnlyAtEntries: a context starts (context.Background or context.TODO) only in
// cmd/buenzli's main: main is the one root. It makes the signal context (Ctrl-C, SIGTERM) and hands
// it to the CLI, which passes it to every subcommand's Main, the hook and the explain entries.
// Non-test code only; tests start their own. Every other function takes ctx from its caller, so a
// signal, a deadline and the logger reach it. A site entry is one function (file#function); a new
// call elsewhere fails here.
func TestRootContextOnlyAtEntries(t *testing.T) {
	root := repoRoot(t)
	class := "context.Background or context.TODO outside an entry"
	rest, unused := outsideSites(rootContextSites(t, root, goFiles(t, root, false, shipped...)), map[string]string{
		"core/go/cmd/buenzli/main.go#main": "the one root: the signal context of the binary",
	})
	for _, site := range unused {
		t.Errorf("%s: allowed site %s has no call any more; drop it from the list", class, site)
	}
	for _, pos := range rest {
		t.Errorf("%s: %s (take ctx from the caller)", class, pos)
	}
}

// The walk finds a call in a method and in a function literal, and skips comments and other
// packages' Background.
func TestRootContextSitesReadTheSyntaxTree(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\nimport \"context\"\n\n" +
		"// context.Background() in a comment\n" +
		"func f() { _ = context.Background() }\n" +
		"type T struct{}\n\n" +
		"func (*T) m() { go func() { _ = context.TODO() }() }\n" +
		"func g() { _ = other.Background() }\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range rootContextSites(t, dir, []string{"x.go"}) {
		got = append(got, h.pos+" "+h.site)
	}
	want := []string{"x.go:6 x.go#f", "x.go:9 x.go#T.m"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// privateID matches the ids of the private plans and reviews: a phase (P, a digit, an optional
// letter of either case and an optional dash and number), a plan task ("Task" and a number), a
// field-report or review finding (FR, IDIOM or AFTER, a dash and a number) and an owner ruling (O,
// a dash and a number). A public comment says the reason in words instead; the ids point nowhere
// outside the private repo (TestPrivateIDSitesReadComments shows the forms). The Python twin is
// PRIVATE_ID in scripts/test/test_private_citations.py; keep the two one grammar.
var privateID = regexp.MustCompile(`\bP[0-9][a-zA-Z]?(-[0-9]+)?\b|\bTask [0-9]+\b|\b(FR|IDIOM|AFTER|O)-[0-9]+\b`)

// privateIDSites are "file:line" of every comment line of files that names a private id. It reads
// the comments of the syntax tree, so the same text in a string (a plan heading in a test fixture)
// is no hit.
func privateIDSites(t *testing.T, root string, files []string) []string {
	t.Helper()
	var out []string
	fset := token.NewFileSet()
	for _, rel := range files {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, rel, src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, group := range f.Comments {
			for _, c := range group.List {
				for i, line := range strings.Split(c.Text, "\n") {
					if privateID.MatchString(line) {
						out = append(out, rel+":"+strconv.Itoa(fset.Position(c.Pos()).Line+i))
					}
				}
			}
		}
	}
	return out
}

// TestNoPrivateIDsInComments: no comment of a Go file (shipped code, tests and the golden runner)
// names a private phase, task or finding id; it is the class the final review of the Go
// code-quality round found in seven comments.
func TestNoPrivateIDsInComments(t *testing.T) {
	root := repoRoot(t)
	files := goFiles(t, root, true, append(shipped, "harnesses")...)
	for _, pos := range privateIDSites(t, root, files) {
		t.Errorf("private id in a comment: %s (say the reason in words)", pos)
	}
}

// The comment reader finds an id in a line and a block comment, on the right line, and skips the
// same text in a string and look-alikes (`P256`, `TaskRunner 4`, `FR-x`).
func TestPrivateIDSitesReadComments(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\n" +
		"// checked in the P0 spike\n" +
		"var a = \"### Task 1: A\"\n" +
		"/* first line\n   until P6d-13 */\n" +
		"var b = 1 // FR-20 fixed it\n" +
		"// P256 curve, TaskRunner 4, FR-x, AFTER-, P6dx\n" +
		"// a Task 4 review\n" +
		"// phase P6D-1 and ruling O-7, not ISO-8601\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got := privateIDSites(t, dir, []string{"x.go"})
	want := []string{"x.go:3", "x.go:6", "x.go:7", "x.go:9", "x.go:10"}
	if !slices.Equal(got, want) {
		t.Errorf("privateIDSites(x.go) = %q, want %q", got, want)
	}
}
