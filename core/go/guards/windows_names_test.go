package guards

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestNoFileNameWindowsRefuses: a test that makes a file or folder gives it a name every system
// takes, or says in the same function what it does on Windows (runtime.GOOS), or stands in a file
// that is not built there. Else the test is red on Windows only, and first in the public CI.
func TestNoFileNameWindowsRefuses(t *testing.T) {
	root := repoRoot(t)
	files := goFiles(t, root, true, "core", "stacks", "harnesses", "scripts")
	for _, site := range refusedNames(t, root, files) {
		t.Errorf("a name that Windows refuses: %s", site)
	}
}

// refusedName matches a path with a part that Windows does not take: one of the characters it
// reserves, a dot or space at the end, or the name of a device. It misses a line end in a name: a
// literal with one is the text of the file.
var refusedName = regexp.MustCompile(`[<>:"|?*]|[^./][. ](/|$)|(?i:(^|/)(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.[^/]*)?(/|$))`)

// drive is the start of an absolute path on Windows, whose colon is right.
var drive = regexp.MustCompile(`^[A-Za-z]:[/\\]`)

// makesFile matches the functions that make a file from a path: those of package os and the tests'
// own helpers. namesOnly are those among them that take no text.
var (
	makesFile = regexp.MustCompile(`^(WriteFile|OpenFile|Create|Mkdir|MkdirAll|Rename|Symlink|Link|put\w*|write\w*|mkdir\w*|commit\w*)$`)
	namesOnly = regexp.MustCompile(`^(Mkdir|MkdirAll|Rename|Symlink|Link|mkdir\w*)$`)
)

// refusedNames are the calls in files that make a file under a refused name written as a literal,
// each as "file:line name". The name is an argument of such a function, a part of a filepath.Join in
// one, or a key of a map[string]string handed to any function: the tests' helpers take a tree of files
// so. It does not see a name that comes from a variable, a table or fmt.Sprintf, nor a function that
// skips Windows through a helper.
func refusedNames(t *testing.T, root string, files []string) []string {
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
		if notOnWindows(rel, f) {
			continue
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || asksForSystem(fn) {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				names := pathArgs(call)
				for _, arg := range call.Args {
					if _, isMap := arg.(*ast.CompositeLit); !isMap && !slices.Contains(names, arg) {
						continue
					}
					for _, lit := range nameLiterals(arg) {
						name, err := strconv.Unquote(lit.Value)
						if err == nil && !strings.Contains(name, "\n") && refusedName.MatchString(drive.ReplaceAllString(name, "")) {
							out = append(out, rel+":"+strconv.Itoa(fset.Position(lit.Pos()).Line)+" "+strconv.Quote(name))
						}
					}
				}
				return true
			})
		}
	}
	return out
}

// notOnWindows reports whether the file rel is left out of a build for Windows, by its name or its
// build line.
func notOnWindows(rel string, f *ast.File) bool {
	base := strings.TrimSuffix(strings.TrimSuffix(rel, ".go"), "_test")
	if slices.ContainsFunc([]string{"_unix", "_linux", "_darwin", "_other"}, func(s string) bool { return strings.HasSuffix(base, s) }) {
		return true
	}
	for _, group := range f.Comments {
		for _, c := range group.List {
			if c.Pos() < f.Package && strings.HasPrefix(c.Text, "//go:build") && regexp.MustCompile(`!windows|\bunix\b|\blinux\b`).MatchString(c.Text) {
				return true
			}
		}
	}
	return false
}

// calledName is the last name of the function that call calls.
func calledName(call *ast.CallExpr) string {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	}
	return ""
}

// asksForSystem reports whether fn reads runtime.GOOS.
func asksForSystem(fn *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "GOOS" {
			found = true
		}
		return !found
	})
	return found
}

// pathArgs are the arguments of call that can be a path, none when it makes no file: all but t, a
// mode at the end, and the text before it, which is the last argument left when there are several.
func pathArgs(call *ast.CallExpr) []ast.Expr {
	name := calledName(call)
	if !makesFile.MatchString(name) {
		return nil
	}
	args := call.Args
	if len(args) > 0 {
		if id, ok := args[0].(*ast.Ident); ok && (id.Name == "t" || id.Name == "tb") {
			args = args[1:]
		}
	}
	if len(args) > 1 {
		if lit, ok := args[len(args)-1].(*ast.BasicLit); ok && lit.Kind == token.INT {
			args = args[:len(args)-1]
		}
	}
	if len(args) > 1 && !namesOnly.MatchString(name) {
		args = args[:len(args)-1]
	}
	return args
}

// nameLiterals are the string literals of arg that name a file: arg itself, the parts of a sum or of
// a filepath.Join or FromSlash, the keys of a map[string]string.
func nameLiterals(arg ast.Expr) []*ast.BasicLit {
	var out []*ast.BasicLit
	switch x := arg.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			out = append(out, x)
		}
	case *ast.BinaryExpr:
		out = append(nameLiterals(x.X), nameLiterals(x.Y)...)
	case *ast.CallExpr:
		if name := calledName(x); name == "Join" || name == "FromSlash" {
			for _, a := range x.Args {
				out = append(out, nameLiterals(a)...)
			}
		}
	case *ast.CompositeLit:
		m, ok := x.Type.(*ast.MapType)
		if !ok {
			return nil
		}
		key, _ := m.Key.(*ast.Ident)
		value, _ := m.Value.(*ast.Ident)
		if key == nil || value == nil || key.Name != "string" || value.Name != "string" {
			return nil
		}
		for _, e := range x.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				out = append(out, nameLiterals(kv.Key)...)
			}
		}
	}
	return out
}

func TestRefusedNamesReadsTheSyntaxTree(t *testing.T) {
	root := t.TempDir()
	for name, src := range map[string]string{
		"a_test.go": `package a
func f(t *testing.T) {
	put(t, filepath.Join(root, "apps", "x*", "b.txt"), "star\n")
	os.WriteFile(dir+"/a:b", nil, 0o644)
	os.MkdirAll(filepath.Join(dir, filepath.FromSlash("nul/x")), 0o755)
	writeFiles(t, root, map[string]string{"ok.md": "a: b?", "what?.md": ""})
	put(t, root, "end.", "")
	put(t, "ok", "a: b?", 0o644)
	repo(t, map[string]string{"q?/a": "x"})
	os.Rename("C:/ok", "C:/a|b")
	count(t, map[string]int{"a: b": 1})
	put(t, filepath.Join(root, "..", ".github", "x[1].md"), "a*b: c?")
	read(t, "x*")
}
// k has runtime.GOOS in a comment only.
func k(t *testing.T) { commitFile(t, root, "a*", "x") }
func g(t *testing.T) {
	if runtime.GOOS == "windows" {
		return
	}
	put(t, "a*", "")
}
`,
		"b_unix_test.go": "package a\nfunc h() { put(t, \"a*\", \"\") }\n",
		"c_test.go":      "//go:build !windows\n\npackage a\n\nfunc h() { put(t, \"a*\", \"\") }\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := refusedNames(t, root, []string{"a_test.go", "b_unix_test.go", "c_test.go"})
	want := []string{`a_test.go:3 "x*"`, `a_test.go:4 "/a:b"`, `a_test.go:5 "nul/x"`, `a_test.go:6 "what?.md"`, `a_test.go:7 "end."`,
		`a_test.go:9 "q?/a"`, `a_test.go:10 "C:/a|b"`, `a_test.go:16 "a*"`}
	if !slices.Equal(got, want) {
		t.Errorf("refusedNames = %q, want %q", got, want)
	}
}
