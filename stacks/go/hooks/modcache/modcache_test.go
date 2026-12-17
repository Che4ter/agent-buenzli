package modcache

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

func TestMissing(t *testing.T) {
	tests := []struct {
		name, text string
		wantLine   string
		wantOK     bool
	}{
		{"vet with GOPROXY=off",
			"go: downloading example.com/dep v1.0.0\npkg/file.go:9:2: module lookup disabled by GOPROXY=off\n",
			"pkg/file.go:9:2: module lookup disabled by GOPROXY=off", true},
		{"missing go.sum entry",
			"a.go:3:8: missing go.sum entry for module providing package example.com/dep (imported by example.com/demo); to add:\n\tgo get example.com/demo\n",
			"a.go:3:8: missing go.sum entry for module providing package example.com/dep (imported by example.com/demo); to add:", true},
		{"mod=mod lookup",
			"a.go:3:8: cannot find module providing package example.com/dep: import lookup disabled by -mod=readonly",
			"a.go:3:8: cannot find module providing package example.com/dep: import lookup disabled by -mod=readonly", true},
		{"downloading only", "go: downloading example.com/dep v1.0.0\n", "go: downloading example.com/dep v1.0.0", true},
		{"downloading with a compile error", "go: downloading example.com/dep v1.0.0\n# example.com/m\nvet: ./a.go:3:2: undefined: x\n", "", false},
		{"undefined name", "# example.com/m\nvet: a.go:3:2: undefined: x\n", "", false},
		{"no required module", "a.go:3:8: no required module provides package example.com/x; to add it:\n\tgo get example.com/x\n", "", false},
		{"empty", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			line, ok := Missing(tc.text)
			if line != tc.wantLine || ok != tc.wantOK {
				t.Errorf("Missing(%q) = %q, %v, want %q, %v", tc.text, line, ok, tc.wantLine, tc.wantOK)
			}
		})
	}
}

func TestKeyIsNotice(t *testing.T) {
	tests := []struct {
		name string
		k    reported.Key
		want bool
	}{
		{"notice", Key("/p/m"), true},
		{"gofmt finding", reported.Key{File: "/p/m/a.go", Message: "not gofmt-formatted"}, false},
		{"finding with the reason as message on a line", reported.Key{File: "/p/m", Line: 3, Message: Reason}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsNotice(tc.k); got != tc.want {
				t.Errorf("IsNotice(%v) = %v, want %v", tc.k, got, tc.want)
			}
		})
	}
}

func TestNotice(t *testing.T) {
	for _, tc := range []struct{ rel, where string }{{".", "the module at the project root"}, {"svc/api", "the module at svc/api"}} {
		t.Run(tc.rel, func(t *testing.T) {
			got := Notice(tc.rel)
			want := "Go checks skipped in " + tc.where + ": its dependencies are not in the module cache (the hooks never download). Run go mod download there, then the checks resume."
			if got != want || strings.Contains(got, "\n") {
				t.Errorf("Notice(%q) = %q, want %q", tc.rel, got, want)
			}
		})
	}
}

func TestKeyResolvesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if got, want := Key(link), Key(real); got != want || got.File != real {
		t.Errorf("Key(symlink) = %v, want %v", got, want)
	}
	if got := Key("/no/such/dir"); got.File != "/no/such/dir" {
		t.Errorf("Key(missing dir) = %v, want the path as given", got)
	}
}
