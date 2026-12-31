package cargoproj

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

// realCargo runs cargo with args in dir, as the hooks start it.
func realCargo(t *testing.T, dir string, args ...string) toolrun.Output {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	out, err := Run(ctx, toolrun.Call{Dir: dir, Name: "cargo", Args: args, MaxOut: 1 << 20})
	if err != nil {
		t.Fatalf("cargo %v: %v", args, err)
	}
	return out
}

// TestRealTextsClassify holds the texts of Classify against what the cargo here prints.
func TestRealTextsClassify(t *testing.T) {
	const pkg = "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"
	const lock = "version = 4\n\n[[package]]\nname = \"app\"\nversion = \"0.0.9\"\n"
	check := []string{"check", "--offline", "--locked"}
	tests := []struct {
		name     string
		files    map[string]string // over a library package
		args     []string
		clippy   bool // needs cargo-clippy on PATH, else it must not be there
		want     Reason
		wantLine string // a part of the line of Unknown
	}{
		{name: "no lock file", args: check, want: LockMissing},
		{name: "a lock file that does not match", files: map[string]string{"Cargo.lock": lock}, args: check, want: LockOutdated},
		{
			name: "a package below a workspace that does not list it",
			files: map[string]string{
				"Cargo.toml":   "[workspace]\nmembers = []\n",
				"a/Cargo.toml": pkg, "a/src/lib.rs": "",
			},
			args: []string{"metadata", "--no-deps", "--offline", "--format-version", "1", "--manifest-path", "a/Cargo.toml"},
			want: NotAMember,
		},
		{
			name:  "a registry crate that is not here",
			files: map[string]string{"Cargo.toml": pkg + "[dependencies]\nserde = \"1\"\n"},
			args:  []string{"check", "--offline"},
			want:  NotDownloaded,
		},
		{
			name:  "a git dependency that is not here",
			files: map[string]string{"Cargo.toml": pkg + "[dependencies]\nx = { git = \"https://example.invalid/x\" }\n"},
			args:  []string{"check", "--offline"},
			want:  NotDownloaded,
		},
		{
			// `cargo fetch` cannot fill a folder of vendored sources.
			name: "a crate that a vendor folder lacks",
			files: map[string]string{
				"Cargo.toml":         pkg + "[dependencies]\nserde = \"1\"\n",
				".cargo/config.toml": "[source.crates-io]\nreplace-with = \"v\"\n[source.v]\ndirectory = \"vendor\"\n",
				"vendor/.keep":       "",
			},
			args:     []string{"check", "--offline"},
			want:     Unknown,
			wantLine: "no matching package named `serde`",
		},
		{name: "no Clippy", args: []string{"clippy", "--offline"}, want: ClippyMissing},
		{
			name:     "a compile error",
			files:    map[string]string{"src/lib.rs": "pub fn f() -> u32 { \"\" }\n"},
			args:     []string{"check", "--offline"},
			want:     Unknown,
			wantLine: "error[E0308]: mismatched types --> " + filepath.FromSlash("src/lib.rs") + ":1:",
		},
		{
			// What a build script prints is not what cargo states: its texts decide nothing.
			name:     "a build script that names a reason",
			files:    map[string]string{"build.rs": "fn main() {\n    println!(\"cargo::error=the thing is not installed\");\n}\n"},
			args:     []string{"check", "--offline"},
			want:     Unknown,
			wantLine: "error: app@0.1.0: the thing is not installed",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rusttest.NeedTools(t, "cargo")
			if tc.want == ClippyMissing {
				rusttest.PathWithout(t)
			}
			files := map[string]string{"Cargo.toml": pkg, "src/lib.rs": ""}
			for name, content := range tc.files {
				files[name] = content
			}
			out := realCargo(t, build(t, files), tc.args...)
			got, line := Classify(string(out.Stderr))
			if out.Code == 0 || got != tc.want || !strings.Contains(line, tc.wantLine) {
				t.Errorf("cargo %v = exit %d, Classify = %q, %q; want %q, %q\n%s", tc.args, out.Code, got, line, tc.want, tc.wantLine, out.Stderr)
			}
		})
	}
}
