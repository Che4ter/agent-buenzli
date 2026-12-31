package vetchanged

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestWithTheRealGofmt: only the changed lines count, with "\r\n" too, and a file without a last line break.
func TestWithTheRealGofmt(t *testing.T) {
	needGo(t)
	const old = "package m\n\nfunc  old() {}\n\nfunc one() {}\n"
	for name, tc := range map[string]struct{ head, now, want string }{
		"an old unformatted line":     {head: old, now: old + "\nfunc two() {}\n"},
		"a new one beside it":         {head: old, now: old + "\nfunc  two() {}\n", want: "line 7 is not formatted as gofmt formats it"},
		"line breaks of Windows":      {head: "package m\r\n", now: "package m\r\n\r\nfunc one() {}\r\n"},
		"unformatted, of Windows too": {head: "package m\r\n", now: "package m\r\n\r\nfunc  one() {}\r\n", want: "line 3 is not formatted as gofmt formats it"},
		"a new field moves the types above": {head: "package m\n\ntype T struct {\n\tA int\n\tB string\n}\n",
			now: "package m\n\ntype T struct {\n\tA int\n\tB string\n\tLongName int\n}\n", want: "lines 4-5 are not formatted as gofmt formats them"},
		"a new key moves the values around": {head: "package m\n\nvar m = map[string]int{\n\t\"a\": 1,\n\t\"b\": 2,\n}\n",
			now: "package m\n\nvar m = map[string]int{\n\t\"a\": 1,\n\t\"long\": 3,\n\t\"b\": 2,\n}\n", want: "lines 4, 6 are not formatted as gofmt formats them"},
		"a new comment moves the ones above": {head: "package m\n\nconst (\n\ta = 1 // x\n\tb = 2 // y\n)\n",
			now: "package m\n\nconst (\n\ta = 1 // x\n\tb = 2 // y\n\tcc = 3 // z\n)\n", want: "lines 4-5 are not formatted as gofmt formats them"},
		"no last line break": {head: "package m\n", now: "package m\n\nfunc one() {}", want: "line 3 is not formatted as gofmt formats it"},
	} {
		t.Run(name, func(t *testing.T) {
			root := module(t, map[string]string{"a.go": tc.head})
			gitIn(t, root, "init", "-q")
			gitIn(t, root, "-c", "core.autocrlf=false", "add", "-A")
			gitIn(t, root, "commit", "-q", "-m", "init")
			if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(tc.now), 0o600); err != nil {
				t.Fatal(err)
			}
			want := ""
			if tc.want != "" {
				want = header + "\n- a.go: " + tc.want
			}
			toldOnce(t, hook{}, root, "a.go", t.TempDir(), want)
		})
	}
}

// TestWithTheRealGo: what the installed go prints for a package that it does not vet is read right.
func TestWithTheRealGo(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go on PATH")
	}
	const (
		broken  = "Not checked by go vet (a package it imports does not build): "
		leftOut = "Not checked by go vet (not in this host's build): "
	)
	files := map[string]string{
		"x/internal/y/y.go": "package y\n",
		"inter/a.go":        "package inter\n\nimport _ \"example.com/m/x/internal/y\"\n",
		"user/a.go":         "package user\n\nimport _ \"example.com/m/inter\"\n",
		"tests/a_test.go":   "package tests\n",
		"needs/a.go":        "package needs\n\nimport _ \"example.com/m/tests\"\n",
		"c1/a.go":           "package c1\n\nimport _ \"example.com/m/c2\"\n",
		"c2/a.go":           "package c2\n\nimport _ \"example.com/m/c1\"\n",
		"cyc/a.go":          "package cyc\n\nimport _ \"example.com/m/c1\"\n",
		"syntax/a.go":       "package syntax\n\nfunc {\n",
		"line/a.go":         "package line\n\n//line ../user/x.go:10\nfunc f() { undefined() }\n",
		"yacc/a.go":         "package yacc\n\n//line gen.y:12\nfunc f() { undefined() }\n",
		"noyacc/a.go":       "//line gen.y:12\npackage 5\n",
		"onyacc/a.go":       "package onyacc\n\nimport _ \"example.com/m/yacc\"\n",
		"twin/a.go":         "package twin\n\nimport _ \"example.com/m/twin_test\"\n",
		"twin_test/a.go":    "package other\n\nfunc f() { undefined() }\n",
		"ext/a.go":          "package ext\n",
		"ext/a_test.go":     "package ext_test\n\nfunc f() { undefined() }\n",
		"build/a.go":        "package build\n",
		"build/tag.go":      "//go:build e2e\n\npackage build\n\nimport \"fmt\"\n\nfunc f() { fmt.Printf(\"%d\", \"x\") }\n",
		"build/_x.go":       "package build\n",
		"build/c.go":        "package build\n\nimport \"C\"\n",
		"only/a.go":         "//go:build e2e\n\npackage only\n",
	}
	for name, tc := range map[string]struct {
		edit string
		env  map[string]string
		want string
	}{
		"its own forbidden import":           {edit: "inter/a.go"},
		"the forbidden import of another":    {edit: "user/a.go", want: broken + "user"},
		"an import with test files only":     {edit: "needs/a.go", want: broken + "needs"},
		"its own import cycle":               {edit: "c1/a.go"},
		"the import cycle of others":         {edit: "cyc/a.go", want: broken + "cyc"},
		"its own syntax error":               {edit: "syntax/a.go"},
		"its own error behind //line":        {edit: "line/a.go"},
		"its own error behind gen.y":         {edit: "yacc/a.go"},
		"its own load error behind gen.y":    {edit: "noyacc/a.go"},
		"an error behind gen.y of another":   {edit: "onyacc/a.go", want: broken + "onyacc"},
		"an import named as its tests":       {edit: "twin/a.go", want: broken + "twin"},
		"its own external tests":             {edit: "ext/a.go"},
		"a tag that is not set":              {edit: "build/tag.go", want: leftOut + "build/tag.go"},
		"a tag that GOFLAGS sets, in quotes": {edit: "build/tag.go", env: map[string]string{"GOFLAGS": "'-tags=e2e'"}, want: header + "\n- build/tag.go:7: fmt.Printf format %d has arg \"x\" of wrong type string (printf)"},
		"a name with an underscore":          {edit: "build/_x.go", want: leftOut + "build/_x.go"},
		"cgo that is off":                    {edit: "build/c.go", want: leftOut + "build/c.go"},
		"the only file of its folder":        {edit: "only/a.go", want: leftOut + "only/a.go"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CGO_ENABLED", "0")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			root := module(t, files)
			toldOnce(t, hook{}, root, tc.edit, t.TempDir(), tc.want)
		})
	}
}
