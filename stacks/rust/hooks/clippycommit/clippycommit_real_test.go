package clippycommit

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

const returns = "clippy::needless_return: unneeded `return` statement"

// pkgManifest is the Cargo.toml of a member.
func pkgManifest(name, more string) string {
	return "[package]\nname = \"" + name + "\"\nversion = \"0.1.0\"\nedition = \"2021\"\n" + more
}

// function is a function with a return that Clippy finds needless: its finding is at its second
// line.
func function(name string) string {
	return "pub fn " + name + "() -> u32 {\n    return 1;\n}\n"
}

// local is function for a binary, which has no public items.
func local(name string) string {
	return "#[allow(dead_code)]\nfn " + name + "() -> u32 {\n    return 1;\n}\n"
}

// A workspace of a library, a package with a library and a binary that depend on it, and a binary.
// Each file holds a finding before any change.
var realFiles = map[string]string{
	"Cargo.toml":       "[workspace]\nmembers = [\"app\", \"base\", \"tool\"]\nresolver = \"2\"\n",
	"base/Cargo.toml":  pkgManifest("base", ""),
	"base/src/lib.rs":  function("old"),
	"app/Cargo.toml":   pkgManifest("app", "[dependencies]\nbase = { path = \"../base\" }\n"),
	"app/src/lib.rs":   function("old"),
	"app/src/main.rs":  "fn main() {\n    app::old();\n    base::old();\n}\n",
	"tool/Cargo.toml":  pkgManifest("tool", ""),
	"tool/src/main.rs": "fn main() {}\n" + local("old"),
	// clippy.toml: a body of more than three lines is too long, where the lint is on.
	"clippy.toml": "too-many-lines-threshold = 3\n",
}

// project is a repository that the cases change and reset; its build folder stays.
type project struct {
	root  string
	calls []toolrun.Call // of cargo, in the last run
}

func newProject(t *testing.T) *project {
	t.Helper()
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	for name, content := range realFiles {
		write(t, root, name, content)
	}
	write(t, root, ".gitignore", "target\n")
	p := &project{root: root}
	out, err := p.cargo(t, "generate-lockfile", "--offline")
	if err != nil || out.Code != 0 {
		t.Fatalf("cargo generate-lockfile: %v: %s", err, out.Stderr)
	}
	rusttest.Git(t, root, "init", "-q")
	rusttest.Git(t, root, "add", ".")
	rusttest.Git(t, root, "commit", "-qm", "c")
	return p
}

func (p *project) cargo(t *testing.T, args ...string) (toolrun.Output, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	return cargoproj.Run(ctx, toolrun.Call{Dir: p.root, Name: "cargo", Args: args})
}

// reset brings the files back to the committed ones.
func (p *project) reset(t *testing.T) {
	t.Helper()
	rusttest.Git(t, p.root, "checkout", "-q", "--", ".")
	rusttest.Git(t, p.root, "clean", "-qfd")
}

// hook runs the hook for a commit as the binary does, for an agent that was told nothing yet
// unless data names the folder of an earlier run.
func (p *project) hook(t *testing.T, data string, budget time.Duration) []string {
	t.Helper()
	p.calls = nil
	h := check(cargoproj.Seams{Run: func(ctx context.Context, c toolrun.Call) (toolrun.Output, error) {
		p.calls = append(p.calls, c)
		return cargoproj.Run(ctx, c)
	}})
	env := model.HookEnv{DataDir: data, Options: model.NewOptions(map[string]any{"budget_ms": json.Number(strconv.FormatInt(budget.Milliseconds(), 10))})}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	d, err := h.Commit()(ctx, commit(p.root, "git commit -m x"), env)
	if err != nil || len(d.Block) != 0 {
		t.Fatalf("handle = %+v, %v; want no error and no block", d, err)
	}
	return d.Context
}

// run is hook with a budget that no case reaches.
func (p *project) run(t *testing.T) []string {
	t.Helper()
	return p.hook(t, t.TempDir(), time.Minute)
}

// joined is the one message that holds the lines.
func joined(lines ...string) []string {
	return []string{strings.Join(lines, "\n")}
}

func (p *project) expect(t *testing.T, got, want []string) {
	t.Helper()
	if diff := cmp.Diff(want, got); diff != "" {
		var stderr strings.Builder
		for _, c := range p.calls {
			stderr.WriteString(strings.Join(c.Args, " ") + "\n")
		}
		t.Errorf("hook (-want +got):\n%s\ncalls:\n%s", diff, stderr.String())
	}
}

func (p *project) usesLib(t *testing.T) bool {
	t.Helper()
	i := slices.IndexFunc(p.calls, func(c toolrun.Call) bool { return c.Args[0] == "clippy" })
	if i < 0 {
		t.Fatalf("Clippy did not run: %v", p.calls)
	}
	return slices.Contains(p.calls[i].Args, "--lib")
}

func TestRealCommit(t *testing.T) {
	rusttest.NeedTools(t, "cargo", "cargo-clippy", "git")
	p := newProject(t)
	// The cases share the build folder, so they run one after the other.
	change := func(t *testing.T, files map[string]string) {
		t.Helper()
		p.reset(t)
		for name, content := range files {
			write(t, p.root, name, content)
		}
	}
	// Three lines are added to each: the findings are at line 5 of a library, and in the binary at
	// line 5 of its file.
	tests := realFiles["base/src/lib.rs"] + "#[cfg(test)]\nmod tests {\n    #[test]\n    fn t() {\n        fn two() -> u32 {\n            return 2;\n        }\n        assert_eq!(two(), 2);\n    }\n}\n"
	baseNew := realFiles["base/src/lib.rs"] + function("new")
	toolNew := realFiles["tool/src/main.rs"] + local("new")
	inBase := "- base/src/lib.rs:5: " + returns
	inTool := "- tool/src/main.rs:8: " + returns

	t.Run("libraries and binaries", func(t *testing.T) {
		change(t, map[string]string{
			"base/src/lib.rs":  realFiles["base/src/lib.rs"] + function("new") + strings.TrimPrefix(tests, realFiles["base/src/lib.rs"]),
			"app/src/main.rs":  realFiles["app/src/main.rs"] + local("new"),
			"tool/src/main.rs": toolNew,
		})
		data := t.TempDir()
		// Both builds of the library report line 5, which is told once; line 12 is in the test
		// build alone.
		p.expect(t, p.hook(t, data, time.Minute), joined(header, "- app/src/main.rs:7: "+returns, inBase,
			"- base/src/lib.rs:12: "+returns, inTool))
		if !p.usesLib(t) {
			t.Error("Clippy ran without --lib for packages with a library")
		}
		p.expect(t, p.hook(t, data, time.Minute),
			[]string{"cargo clippy: 4 findings told before are still open on the lines this commit changes."})
	})
	t.Run("a binary alone", func(t *testing.T) {
		change(t, map[string]string{"tool/src/main.rs": toolNew})
		p.expect(t, p.run(t), joined(header, inTool))
		if p.usesLib(t) {
			t.Error("Clippy ran with --lib for a package without a library")
		}
	})
	t.Run("a function that grows", func(t *testing.T) {
		long := "#![warn(clippy::too_many_lines)]\npub fn long() {\n    let _a = 1;\n    let _b = 2;\n    let _c = 3;\n    let _d = 4;\n"
		old := realFiles["base/src/lib.rs"] // app uses it
		change(t, map[string]string{"base/src/lib.rs": long + "}\n" + old})
		rusttest.Git(t, p.root, "commit", "-qam", "long")
		defer rusttest.Git(t, p.root, "reset", "-q", "--hard", "HEAD~1")
		// The lint points at the signature, which the change does not touch.
		write(t, p.root, "base/src/lib.rs", long+"    let _e = 5;\n}\n"+old)
		p.expect(t, p.run(t), nil)
		write(t, p.root, "base/src/lib.rs", strings.Replace(long, "long()", "longer()", 1)+"}\n"+old)
		p.expect(t, p.run(t), joined(header, "- base/src/lib.rs:2: clippy::too_many_lines: this function has too many lines (4/3)"))
	})
	t.Run("no lock file", func(t *testing.T) {
		change(t, map[string]string{"base/src/lib.rs": baseNew})
		if err := os.Remove(filepath.Join(p.root, "Cargo.lock")); err != nil {
			t.Fatal(err)
		}
		p.expect(t, p.run(t), joined(skipLine("Cargo.lock is missing", "Run cargo generate-lockfile")))
		if _, err := os.Stat(filepath.Join(p.root, "Cargo.lock")); !os.IsNotExist(err) {
			t.Errorf("Cargo.lock after the hook: %v, want none", err)
		}
	})
	t.Run("a lock file that does not match", func(t *testing.T) {
		change(t, map[string]string{
			"base/src/lib.rs": baseNew,
			"base/Cargo.toml": strings.Replace(realFiles["base/Cargo.toml"], "0.1.0", "0.2.0", 1),
		})
		p.expect(t, p.run(t), joined(skipLine("Cargo.lock does not match the manifests", "Run cargo check and commit Cargo.lock")))
	})
	t.Run("a member that does not compile", func(t *testing.T) {
		// One job: with more, tool may be checked before base fails, with --keep-going or without.
		t.Setenv("CARGO_BUILD_JOBS", "1")
		change(t, map[string]string{
			"base/src/lib.rs":  realFiles["base/src/lib.rs"] + "pub fn new() -> u32 {\n    \"\"\n}\n",
			"app/src/lib.rs":   realFiles["app/src/lib.rs"] + function("new"),
			"tool/src/main.rs": toolNew,
		})
		p.expect(t, p.run(t), joined(header, inTool,
			"Not checked by cargo clippy (does not compile): base (base/src/lib.rs:5: mismatched types)",
			"Not checked by cargo clippy (a crate it depends on was not built): app"))
	})
	t.Run("a build script that fails", func(t *testing.T) {
		change(t, map[string]string{
			"base/build.rs":    "fn main() {\n    println!(\"cargo::error=no such library\");\n    std::process::exit(1);\n}\n",
			"base/src/lib.rs":  baseNew,
			"app/src/lib.rs":   realFiles["app/src/lib.rs"] + function("new"),
			"tool/src/main.rs": toolNew,
		})
		p.expect(t, p.run(t), joined(header, inTool,
			"Not checked by cargo clippy (does not compile): base (failed to run custom build command: no such library)",
			"Not checked by cargo clippy (a crate it depends on was not built): app"))
	})
	t.Run("a library whose users no longer compile", func(t *testing.T) {
		change(t, map[string]string{"base/src/lib.rs": function("renamed")})
		data := t.TempDir()
		p.expect(t, p.hook(t, data, time.Minute), joined(wholeBroken+"app (app/src/main.rs:3: cannot find function `old` in crate `base`)"))
	})
	t.Run("a test that needs what a user switches on", func(t *testing.T) {
		change(t, map[string]string{
			"base/Cargo.toml":  pkgManifest("base", "[features]\nmore = []\n"),
			"base/src/lib.rs":  realFiles["base/src/lib.rs"] + "#[cfg(feature = \"more\")]\npub fn more() {}\n",
			"base/tests/it.rs": "#[test]\nfn t() {\n    base::more();\n}\n" + local("new"),
			"app/Cargo.toml":   strings.Replace(realFiles["app/Cargo.toml"], "../base\"", "../base\", features = [\"more\"]", 1),
		})
		p.expect(t, p.run(t), joined(header, "- base/tests/it.rs:7: "+returns))
	})
	t.Run("a function that is only deleted", func(t *testing.T) {
		p.reset(t)
		write(t, p.root, "base/src/lib.rs", realFiles["base/src/lib.rs"]+"pub fn kept() {}\n")
		rusttest.Git(t, p.root, "commit", "-qam", "kept")
		defer rusttest.Git(t, p.root, "reset", "-q", "--hard", "HEAD~1")
		write(t, p.root, "base/src/lib.rs", "pub fn kept() {}\n")
		p.expect(t, p.run(t), joined(wholeBroken+"app (app/src/main.rs:3: cannot find function `old` in crate `base`)"))
	})
	t.Run("a module file that is only deleted", func(t *testing.T) {
		p.reset(t)
		write(t, p.root, "base/src/lib.rs", realFiles["base/src/lib.rs"]+"mod gone;\n")
		write(t, p.root, "base/src/gone.rs", "")
		rusttest.Git(t, p.root, "add", "-A")
		rusttest.Git(t, p.root, "commit", "-qm", "gone")
		defer rusttest.Git(t, p.root, "reset", "-q", "--hard", "HEAD~1")
		if err := os.Remove(filepath.Join(p.root, "base/src/gone.rs")); err != nil {
			t.Fatal(err)
		}
		got := p.run(t)
		if len(got) != 1 || !strings.HasPrefix(got[0], "Not checked by cargo clippy (does not compile): base (base/src/lib.rs:") {
			t.Errorf("got %q, want that base does not compile", got)
		}
	})
	// Neither package's fault: the workspace compiles.
	t.Run("a feature that an unrelated member switches on", func(t *testing.T) {
		change(t, map[string]string{
			"tool/Cargo.toml":  pkgManifest("tool", "[features]\nmore = []\n"),
			"tool/src/main.rs": "fn main() {}\n",
			"tool/src/lib.rs":  "#[cfg(feature = \"more\")]\npub fn more() {}\n",
			"extra/Cargo.toml": pkgManifest("extra", "[dependencies]\ntool = { path = \"../tool\", features = [\"more\"] }\n"),
			"extra/src/lib.rs": "",
			"Cargo.toml":       "[workspace]\nmembers = [\"app\", \"base\", \"extra\", \"tool\"]\nresolver = \"2\"\n",
			"app/Cargo.toml":   realFiles["app/Cargo.toml"] + "tool = { path = \"../tool\" }\n",
			"app/src/main.rs":  realFiles["app/src/main.rs"] + "#[allow(dead_code)]\nfn needs() {\n    tool::more();\n}\n",
			"base/src/lib.rs":  baseNew,
		})
		if out, err := p.cargo(t, "generate-lockfile", "--offline"); err != nil || out.Code != 0 {
			t.Fatalf("cargo generate-lockfile: %v: %s", err, out.Stderr)
		}
		p.expect(t, p.run(t), joined(header, inBase))
	})
	// cargo 1.100.1 names no failed command then.
	t.Run("a build script that logs an error", func(t *testing.T) {
		change(t, map[string]string{
			"base/build.rs":    "fn main() {\n    println!(\"cargo::error=no such library\");\n}\n",
			"base/src/lib.rs":  baseNew,
			"app/src/lib.rs":   realFiles["app/src/lib.rs"] + function("new"),
			"tool/src/main.rs": toolNew,
		})
		p.expect(t, p.run(t), joined(header, inTool,
			"Not checked by cargo clippy (does not compile): base (failed to run custom build command: no such library)",
			"Not checked by cargo clippy (a crate it depends on was not built): app"))
	})
	t.Run("a denied lint in a library beside a binary", func(t *testing.T) {
		// The second binary needs a feature that is on by default through another: cargo builds it,
		// so it is one of the targets that the denied lint stopped.
		change(t, map[string]string{
			"app/Cargo.toml": realFiles["app/Cargo.toml"] + "[features]\ndefault = [\"all\"]\nall = [\"cli\"]\ncli = []\n" +
				"[[bin]]\nname = \"cli\"\nrequired-features = [\"cli\"]\n",
			"app/src/bin/cli.rs": "fn main() {}\n",
			"app/src/lib.rs":     "#![deny(clippy::needless_return)]\n" + realFiles["app/src/lib.rs"] + function("new"),
		})
		p.expect(t, p.run(t), joined(header, "- app/src/lib.rs:6: "+returns,
			"Not checked by cargo clippy (a denied lint stopped the build): app (app/src/main.rs, app/src/bin/cli.rs)"))
	})
	// A limit: cargo takes an alias of the project's configuration before Clippy.
	t.Run("an alias in place of Clippy", func(t *testing.T) {
		change(t, map[string]string{".cargo/config.toml": "[alias]\nclippy = \"check\"\n", "base/src/lib.rs": baseNew})
		p.expect(t, p.run(t), nil)
	})
	t.Run("a broken clippy.toml", func(t *testing.T) {
		change(t, map[string]string{"clippy.toml": "no-such-key = 1\n", "base/src/lib.rs": baseNew})
		got := p.run(t)
		if len(got) != 1 || !strings.HasPrefix(got[0], "Rust check skipped in the project root: clippy.toml:1: ") {
			t.Errorf("hook = %q, want the place in clippy.toml", got)
		}
	})
}

// The targets that the command does not build, and those that only look like that.
func TestRealTargets(t *testing.T) {
	rusttest.NeedTools(t, "cargo", "cargo-clippy", "git")
	p := newProject(t)
	for name, content := range map[string]string{
		"tool/Cargo.toml": pkgManifest("tool", "[features]\ndefault = [\"all\"]\nall = [\"cli\"]\ncli = []\ngui = []\n"+
			"[[bin]]\nname = \"cli\"\nrequired-features = [\"cli\"]\n[[bin]]\nname = \"gui\"\nrequired-features = [\"gui\"]\n"),
		"tool/src/bin/cli.rs": "fn main() {}\n" + local("new"),
		"tool/src/bin/gui.rs": "fn main() {}\n" + local("new"),
		"tool/benches/b.rs":   "fn main() {}\n" + local("new"),
		// No `mod` line names it: the compiler never reads it.
		"tool/src/unused.rs": local("new"),
	} {
		write(t, p.root, name, content)
	}
	p.expect(t, p.run(t), joined(header, "- tool/src/bin/cli.rs:4: "+returns,
		"Not checked by cargo clippy (a target that this check does not build): tool/benches/b.rs, tool/src/bin/gui.rs"))
}

// Which of the required features cargo has on without a flag: after a denied lint the message
// names the targets that cargo would have built.
func TestRealFeatures(t *testing.T) {
	rusttest.NeedTools(t, "cargo", "cargo-clippy", "git")
	p := newProject(t)
	bin := func(name, feature string) string {
		return "[[bin]]\nname = \"" + name + "\"\nrequired-features = [\"" + feature + "\"]\n"
	}
	files := map[string]string{
		"Cargo.toml":      "[workspace]\nmembers = [\"app\", \"base\", \"tool\", \"win\"]\nresolver = \"2\"\n",
		"base/Cargo.toml": pkgManifest("base", "[features]\ny = []\n"),
		"win/Cargo.toml":  pkgManifest("win", "[features]\ny = []\nz = []\n"),
		"win/src/lib.rs":  "",
		"tool/Cargo.toml": pkgManifest("tool", "[features]\ndefault = [\"win/z\"]\nown = []\n"+
			"[dev-dependencies]\nbase = { path = \"../base\", features = [\"y\"] }\ntool = { path = \".\", features = [\"own\"] }\n"+
			"[build-dependencies]\nhelper = { package = \"app\", path = \"../app\" }\n"+
			"[target.'cfg(windows)'.dependencies]\nwin = { path = \"../win\", features = [\"y\"] }\n"+
			bin("dev", "base/y")+bin("own", "own")+bin("declared", "win/y")+bin("switched", "win/z")),
		"tool/src/lib.rs": "#![deny(clippy::needless_return)]\n" + function("new"),
	}
	for _, name := range []string{"dev", "own", "declared", "switched"} {
		files["tool/src/bin/"+name+".rs"] = "fn main() {}\n" + local("new")
	}
	for name, content := range files {
		write(t, p.root, name, content)
	}
	out, err := p.cargo(t, "generate-lockfile", "--offline")
	if err != nil || out.Code != 0 {
		t.Fatalf("cargo generate-lockfile: %v: %s", err, out.Stderr)
	}
	p.expect(t, p.run(t), joined(header, "- tool/src/lib.rs:3: "+returns,
		"Not checked by cargo clippy (a denied lint stopped the build): tool (tool/src/lib.rs, tool/src/bin/dev.rs, tool/src/bin/own.rs, tool/src/main.rs)",
		"Not checked by cargo clippy (a target that this check does not build): tool/src/bin/declared.rs, tool/src/bin/switched.rs"))
}

// The command that the message names when the budget ends is one that cargo takes.
func TestRealBudget(t *testing.T) {
	rusttest.NeedTools(t, "cargo", "cargo-clippy", "git")
	p := newProject(t)
	write(t, p.root, "base/build.rs", "fn main() {\n    if std::env::var_os(\"BUILD_SLOWLY\").is_some() {\n        std::thread::sleep(std::time::Duration::from_secs(60));\n    }\n}\n")
	// tool is built by then, but for the target that needs a feature.
	write(t, p.root, "tool/Cargo.toml", pkgManifest("tool", "[features]\ngui = []\n[[bin]]\nname = \"gui\"\nrequired-features = [\"gui\"]\n"))
	write(t, p.root, "tool/src/bin/gui.rs", "fn main() {}\n")
	t.Setenv("BUILD_SLOWLY", "1")
	start := time.Now()
	got := p.hook(t, t.TempDir(), 4*time.Second)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("hook took %v with a budget of 4 s and a build of 60 s", took)
	}
	const command = "cargo clippy --locked -p base@0.1.0 -p tool@0.1.0 --lib --bins --tests --examples"
	p.expect(t, got, joined("Not checked by cargo clippy (time): base, tool in the project root."+afterTime+command+continues))
	if err := os.Unsetenv("BUILD_SLOWLY"); err != nil {
		t.Fatal(err)
	}
	out, err := p.cargo(t, strings.Fields(command)[1:]...)
	if err != nil || out.Code != 0 {
		t.Errorf("%s: %v, exit %d: %s", command, err, out.Code, out.Stderr)
	}
	p.expect(t, p.run(t), joined("Not checked by cargo clippy (a target that this check does not build): tool/src/bin/gui.rs"))
}

func TestRealNoClippy(t *testing.T) {
	rusttest.NeedTools(t, "cargo", "git")
	p := newProject(t)
	write(t, p.root, "base/src/lib.rs", realFiles["base/src/lib.rs"]+function("new"))
	rusttest.PathWithout(t)
	p.expect(t, p.run(t), joined(skipLine("Clippy is not installed",
		"Run rustup component add clippy, or install the system's clippy package (a custom toolchain needs its own)")))
}
