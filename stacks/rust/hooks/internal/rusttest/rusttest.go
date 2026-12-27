// Package rusttest is what the tests of the Rust hooks share: the start of Git, and of the real Rust
// tools. Without the build tag rusttools a missing Rust tool skips a test; with it a missing tool, or
// another version than the pinned one, fails it.
package rusttest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
)

// NeedTools skips or fails the test (see MissingTool) unless each tool answers to --version, and
// gives cargo a home of its own, offline, without the settings of the machine that change what it
// builds or where.
func NeedTools(t *testing.T, tools ...string) {
	t.Helper()
	ToolsAnswer(t, tools...)
	t.Setenv("CARGO_HOME", t.TempDir())
	t.Setenv("CARGO_NET_OFFLINE", "true")
	UnsetMachineSettings(t)
}

// ToolsAnswer skips or fails the test unless each tool answers to --version. Being on PATH is not
// enough: rustup's proxies are there without their component. The tagged run also needs the pin.
func ToolsAnswer(t *testing.T, tools ...string) {
	t.Helper()
	t.Setenv("RUSTUP_AUTO_INSTALL", "0")
	for _, tool := range tools {
		if out, err := exec.Command(tool, "--version").CombinedOutput(); err != nil {
			MissingTool(t, tool, fmt.Errorf("%v: %s", err, out))
		}
	}
	checkPin(t, tools)
}

// UnsetMachineSettings unsets the variables that change what Cargo builds or where.
func UnsetMachineSettings(t *testing.T) {
	t.Helper()
	for _, v := range []string{
		"CARGO_TARGET_DIR", "CARGO_BUILD_TARGET_DIR", "CARGO_BUILD_TARGET", "RUSTFLAGS", "CARGO_ENCODED_RUSTFLAGS",
		"CARGO_BUILD_RUSTFLAGS", "RUSTC_WRAPPER", "CARGO_BUILD_RUSTC_WRAPPER", "RUSTC_WORKSPACE_WRAPPER",
		"CARGO_BUILD_WARNINGS", "CLIPPY_CONF_DIR",
	} {
		t.Setenv(v, "") // restores the variable after the test
		if err := os.Unsetenv(v); err != nil {
			t.Fatal(err)
		}
	}
}

// Git runs git in dir with a fixed identity and without commit signing, and fails the test if it
// does not succeed. The repository is one of the test: under a git hook, GIT_DIR and GIT_INDEX_FILE
// would lead it to the user's.
func Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	fixed := []string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}
	out, errOut, code, err := gitrun.RunEnv(t.Context(), dir, gitrun.ForeignEnv(os.Environ()), append(fixed, args...), 0)
	if err != nil || code != 0 {
		t.Fatalf("git %v: exit %d, %v\n%s%s", args, code, err, out, errOut)
	}
}

// PathWithout leaves only cargo, rustc and git on PATH, so that cargo finds no subcommand of its
// own there. It skips the test on Windows.
func PathWithout(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs symbolic links to the tools")
	}
	bin := t.TempDir()
	for _, tool := range []string{"cargo", "rustc", "git"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			MissingTool(t, tool, err)
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}
