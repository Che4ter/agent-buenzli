//go:build rusttools

package rusttest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// MissingTool fails the test: under the tag rusttools the Rust tools are required.
func MissingTool(t *testing.T, tool string, err error) {
	t.Helper()
	t.Fatalf("needs %s: %v", tool, err)
}

// checkPin fails the test unless cargo and Clippy, and cargo-deny when tools names it, are those of
// harnesses/toolchains.txt. rustfmt has a version of its own, so only its presence is checked.
// The file is found from the folder of the tested package, stacks/rust/hooks/<name>.
func checkPin(t *testing.T, tools []string) {
	t.Helper()
	rows, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "harnesses", "toolchains.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var pin []string
	deny := ""
	for line := range strings.Lines(string(rows)) {
		switch f := strings.Fields(line); {
		case len(f) == 2 && f[0] == "rust":
			pin = strings.Split(f[1], ".")
		case len(f) == 3 && f[0] == "cargo-deny":
			deny = f[1]
		}
	}
	if len(pin) != 3 {
		t.Fatal("harnesses/toolchains.txt: no rust row with a version X.Y.Z")
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--version"}, strings.Join(pin, ".")},
		{[]string{"clippy", "--version"}, "0.1." + pin[1]},
	} {
		out, err := exec.Command("cargo", c.args...).Output()
		if f := strings.Fields(string(out)); err != nil || len(f) < 2 || f[1] != c.want {
			t.Fatalf("needs cargo %s: %s, the rust row of harnesses/toolchains.txt first on PATH; got %q, %v",
				strings.Join(c.args, " "), c.want, out, err)
		}
	}
	if slices.Contains(tools, "cargo-deny") {
		out, err := exec.Command("cargo-deny", "--version").Output()
		if f := strings.Fields(string(out)); err != nil || len(f) < 2 || f[1] != deny {
			t.Fatalf("needs cargo-deny --version: %s, the cargo-deny row of harnesses/toolchains.txt (scripts/pinned-cargo-deny) first on PATH; got %q, %v", deny, out, err)
		}
	}
}
