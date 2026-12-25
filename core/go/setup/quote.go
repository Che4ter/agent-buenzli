package setup

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// shell is how the printed commands are quoted for the agent's shell: Codex on Windows runs
// PowerShell, every other case a POSIX shell (Claude Code on Windows uses Git Bash).
type shell struct {
	goos    string
	harness model.Harness
}

func newShell(goos string, harness model.Harness) shell { return shell{goos, harness} }

func (s shell) powershell() bool { return s.goos == "windows" && s.harness == model.Codex }

// forward is p with forward slashes where the shell is a POSIX one on Windows.
func (s shell) forward(p string) string {
	if s.goos == "windows" && !s.powershell() {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

// quote is p as one shell word: single quotes, a `'` inside closes the quote, adds \' and reopens it (POSIX) or is doubled (PowerShell).
func (s shell) quote(p string) string {
	p = s.forward(p)
	if s.powershell() {
		// PowerShell also reads the typographic single quotes as quotes: double them too
		for _, q := range []string{"'", "\u2018", "\u2019", "\u201a", "\u201b"} {
			p = strings.ReplaceAll(p, q, q+q)
		}
		return "'" + p + "'"
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

// posixQuote is p as one POSIX shell word whatever the harness: single quotes, a `'` inside
// closes the quote, adds \' and reopens it. The words of the pre-commit gate line use it: that
// line runs under sh, never under the agent's shell.
func posixQuote(p string) string {
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

// command is the exact command that runs this binary from the agent's shell: the quoted
// <plugin root>/bin/buenzli (the launcher), or on Codex for Windows `& '<the running .exe>'`.
func (s shell) command(pluginRoot, exe string) string {
	if s.powershell() {
		return "& " + s.quote(exe)
	}
	if pluginRoot == "" {
		return s.quote(exe)
	}
	return s.quote(strings.TrimRight(s.forward(pluginRoot), "/") + "/bin/buenzli")
}

// hasBinary is whether command can name the binary: the plugin root's launcher, or on Codex for
// Windows the running .exe; decided before quoting.
func (s shell) hasBinary(pluginRoot, exe string) bool {
	if s.powershell() {
		return exe != ""
	}
	return pluginRoot != "" || exe != ""
}

// ResetCommand is the line that runs this binary's `setup reset` with the folders given ("" =
// left out), for the message about a decline file that cannot be read. It is quoted for a POSIX
// shell; on Windows the PowerShell form (Codex) follows it, because the caller's shell is not
// known and the two quote a ' differently.
func ResetCommand(dataDir, projectDir string) string {
	return resetCommand(runtime.GOOS, runningBinary(), dataDir, projectDir)
}

func resetCommand(goos, exe, dataDir, projectDir string) string {
	line := resetLine(newShell(goos, model.Claude), exe, dataDir, projectDir)
	if goos == "windows" {
		line += " (in PowerShell: " + resetLine(newShell(goos, model.Codex), exe, dataDir, projectDir) + ")"
	}
	return line
}

// resetLine is resetCommand's line for one shell.
func resetLine(sh shell, exe, dataDir, projectDir string) string {
	line := "buenzli"
	if exe != "" {
		line = sh.command("", exe)
	}
	line += " setup reset"
	if dataDir != "" {
		line += " --data-dir " + sh.quote(dataDir)
	}
	if projectDir != "" {
		line += " --project-dir " + sh.quote(projectDir)
	}
	return line
}

// runningBinary is the running binary, symlinks resolved ("" when unknown).
func runningBinary() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe
}
