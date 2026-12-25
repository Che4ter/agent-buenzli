package lintsetup

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

// TestRealSetup runs both detectors as the setup check does, with the cargo here (1.100 or newer,
// which reads the publish age).
func TestRealSetup(t *testing.T) {
	rusttest.NeedTools(t, "cargo", "git")
	// The publish age is offered only to a cargo that reads it.
	out, err := exec.Command("cargo", "--version").Output()
	var major, minor int
	if _, scanErr := fmt.Sscanf(string(out), "cargo %d.%d", &major, &minor); err != nil || scanErr != nil || major == 1 && minor < ageMinor {
		rusttest.MissingTool(t, "cargo 1.100 or newer", fmt.Errorf("cargo --version: %q, %v", out, err))
	}
	const member = "[package]\nname = \"a\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"
	root := gitRepo(t, map[string]string{
		"Cargo.toml":   "[workspace]\nmembers = [\"a\"]\nresolver = \"2\"\n",
		"a/Cargo.toml": member, "a/src/lib.rs": "", "a/src/main.rs": "fn main() {}\n",
	})
	detect := func(name string) setup.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		res, err := Detectors()[name](ctx, probe(root))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
	missing := func(vars map[string]string) setup.Result {
		vars["workspace"] = root
		return setup.Result{Missing: true, Root: root, Vars: vars}
	}
	check := func(when, name string, want setup.Result) {
		t.Helper()
		if diff := cmp.Diff(want, detect(name)); diff != "" {
			t.Errorf("%s %s (-want +got):\n%s", name, when, diff)
		}
	}
	check("without a table", "rust.lints_table", missing(map[string]string{"state": "missing", "table": "binary", "libraries": "a", "members": "a"}))
	check("without the key", "rust.min_publish_age", missing(map[string]string{"workspaces": "."}))

	write(t, filepath.Join(root, "Cargo.toml"), "[workspace]\nmembers = [\"a\"]\nresolver = \"2\"\n[workspace.lints.rust]\nunsafe_code = \"forbid\"\n")
	write(t, filepath.Join(root, "a", "Cargo.toml"), member+"[lints]\nworkspace = true\n")
	write(t, filepath.Join(root, ".cargo", "config.toml"), "[registry]\nglobal-min-publish-age = \"14 days\"\n")
	check("with the tables", "rust.lints_table", setup.Result{})
	check("with the key", "rust.min_publish_age", setup.Result{})
}
