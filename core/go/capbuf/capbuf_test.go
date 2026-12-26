package capbuf

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriterKeepsTheFirstBytes(t *testing.T) {
	for name, tc := range map[string]struct {
		in      []string
		want    string
		wantCut bool
	}{
		"below the limit": {[]string{"abc"}, "abc", false},
		"at the limit":    {[]string{"abcd", "e"}, "abcde", false},
		"over the limit":  {[]string{"abcd", "efg", "h"}, "abcde", true},
		"nothing":         {nil, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			w := New(5)
			for _, s := range tc.in {
				if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
					t.Errorf("Write(%q) = %d, %v, want %d, nil", s, n, err, len(s))
				}
			}
			if got := w.String(); got != tc.want {
				t.Errorf("String() = %q, want %q", got, tc.want)
			}
			if got := string(w.Bytes()); got != tc.want {
				t.Errorf("Bytes() = %q, want %q", got, tc.want)
			}
			if got := w.Cut(); got != tc.wantCut {
				t.Errorf("Cut() = %v, want %v", got, tc.wantCut)
			}
		})
	}
}

// io.Copy, which os/exec uses on a child's pipe, takes a ReadFrom of the writer over its Write.
func TestCopyStaysWithinTheLimit(t *testing.T) {
	w := New(5)
	src := struct{ io.Reader }{strings.NewReader("abcdefgh")} // no WriteTo, like a pipe
	if _, err := io.Copy(w, src); err != nil {
		t.Fatal(err)
	}
	if got := w.String(); got != "abcde" || !w.Cut() {
		t.Errorf("after io.Copy: String() = %q, Cut() = %v, want %q, true", got, w.Cut(), "abcde")
	}
}

func TestChildOutputStaysWithinTheLimit(t *testing.T) {
	w := New(64)
	cmd := exec.CommandContext(t.Context(), "go", "help", "build") // far longer than the limit
	cmd.Stdout = w
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if got := w.String(); len(got) != 64 || !w.Cut() {
		t.Errorf("child output kept %d bytes, Cut() = %v, want 64, true", len(got), w.Cut())
	}
}

// A struct that embeds bytes.Buffer promotes ReadFrom, so a Write method on it that caps the output
// is passed by. No code of the repository embeds one.
func TestNoStructEmbedsABytesBuffer(t *testing.T) {
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	root := filepath.Join(filepath.Dir(self), "..", "..", "..")
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if path != root && errors.Is(err, fs.ErrNotExist) {
			return nil // another suite's output, removed meanwhile
		}
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "_build" || name == "deps") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files++
		for _, found := range embeddedBuffers(f) {
			t.Errorf("%s: struct %s embeds bytes.Buffer; hold it in a named field (see package capbuf)", path, found)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatalf("no Go file below %s", root)
	}
}

// embeddedBuffers is the names (or "literal") of the struct types of f that embed bytes.Buffer.
func embeddedBuffers(f *ast.File) []string {
	var out []string
	names := map[*ast.StructType]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.TypeSpec:
			if s, ok := n.Type.(*ast.StructType); ok {
				names[s] = n.Name.Name
			}
		case *ast.StructType:
			for _, field := range n.Fields.List {
				typ := field.Type
				if star, ok := typ.(*ast.StarExpr); ok {
					typ = star.X
				}
				sel, ok := typ.(*ast.SelectorExpr)
				if !ok || len(field.Names) != 0 || sel.Sel.Name != "Buffer" {
					continue
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "bytes" {
					name := names[n]
					if name == "" {
						name = "literal"
					}
					out = append(out, name)
				}
			}
		}
		return true
	})
	return out
}
