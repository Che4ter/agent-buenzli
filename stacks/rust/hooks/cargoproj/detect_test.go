package cargoproj

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const (
	packageToml = "[package]\nname = \"x\"\n"
	rustConfig  = "stacks = [\"rust\"]\n"
)

// build writes files (path below the root, "/"-separated, to content) into a new folder and
// returns it.
func build(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// join is root joined with a "/"-separated path; "-" stands for no path.
func join(root, path string) string {
	if path == "-" {
		return ""
	}
	return filepath.Join(root, filepath.FromSlash(path))
}

// symlink links name to target, or skips the test where the OS refuses (Windows without the
// privilege).
func symlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Skipf("no symlink: %v", err)
	}
}

func TestPackageRoot(t *testing.T) {
	cases := []struct {
		name       string
		files      map[string]string
		start, top string
		want       string
	}{
		{"file folder in src", map[string]string{"Cargo.toml": packageToml, "src/a/x.rs": ""}, "src/a", ".", "."},
		{"member below a workspace", map[string]string{"Cargo.toml": "[workspace]\n", "crates/app/Cargo.toml": packageToml, "crates/app/src/lib.rs": ""}, "crates/app/src", ".", "crates/app"},
		{"none", map[string]string{"a/x.rs": ""}, "a", ".", "-"},
		{"top is the bound", map[string]string{"Cargo.toml": packageToml, "repo/a/x.rs": ""}, "repo/a", "repo", "-"},
		{"a folder named Cargo.toml is no manifest", map[string]string{"Cargo.toml/x": ""}, ".", ".", "-"},
		{"a file as start", map[string]string{"Cargo.toml": packageToml, "src/lib.rs": ""}, "src/lib.rs", ".", "."},
		{"a file as start, no manifest", map[string]string{"src/lib.rs": ""}, "src/lib.rs", ".", "-"},
		{"config lists rust", map[string]string{"buenzli.toml": rustConfig, "crates/app/Cargo.toml": packageToml}, ".", ".", "."},
		{"config does not list rust", map[string]string{"buenzli.toml": "stacks = [\"go\"]\n", "crates/app/Cargo.toml": packageToml}, ".", ".", "-"},
		{"config does not parse", map[string]string{"buenzli.toml": "stacks = [", "a/x.rs": ""}, "a", ".", "-"},
		{"a manifest wins over the config", map[string]string{"buenzli.toml": rustConfig, "a/Cargo.toml": packageToml}, "a", ".", "a"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := build(t, c.files)
			start, top := join(root, c.start), join(root, c.top)
			got, err := PackageRoot(t.Context(), start, top)
			if want := join(root, c.want); err != nil || got != want {
				t.Errorf("PackageRoot(%q, %q) = %q, %v, want %q, nil", start, top, got, err, want)
			}
		})
	}
}

func TestPackageRootSymlinkedStart(t *testing.T) {
	repo := build(t, map[string]string{"a/x.rs": "", "b/Cargo.toml": packageToml, "b/src/x.rs": ""})
	// The folder that holds the link has a manifest: a bound matched by spelling would reach it.
	outside := build(t, map[string]string{"Cargo.toml": packageToml})
	link := filepath.Join(outside, "link")
	symlink(t, repo, link)
	for _, c := range []struct{ name, start, want string }{
		{"the bound holds", "a", "-"},
		{"the root is spelled as the start", "b/src", "b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			start := join(link, c.start)
			got, err := PackageRoot(t.Context(), start, repo)
			if want := join(link, c.want); err != nil || got != want {
				t.Errorf("PackageRoot(%q, %q) = %q, %v, want %q, nil", start, repo, got, err, want)
			}
		})
	}
}

func TestPackageRootWithoutGitStopsBelowHome(t *testing.T) {
	home := build(t, map[string]string{"Cargo.toml": packageToml, "p/a/x.rs": "", "q/Cargo.toml": packageToml, "buenzli.toml": rustConfig})
	t.Setenv("HOME", home)
	for _, c := range []struct{ name, start, want string }{
		{"home does not count", "p/a", "-"},
		{"a package below home counts", "q", "q"},
	} {
		t.Run(c.name, func(t *testing.T) {
			start := join(home, c.start)
			got, err := PackageRoot(t.Context(), start, "")
			if want := join(home, c.want); err != nil || got != want {
				t.Errorf("PackageRoot(%q, \"\") = %q, %v, want %q, nil", start, got, err, want)
			}
		})
	}
}

func TestPackageRootStatError(t *testing.T) {
	root := build(t, map[string]string{"a/x.rs": ""})
	loop := filepath.Join(root, "a", "Cargo.toml")
	symlink(t, loop, loop)
	if got, err := PackageRoot(t.Context(), filepath.Join(root, "a"), root); err == nil || got != "" {
		t.Errorf("PackageRoot with a link loop = %q, %v, want \"\" and an error", got, err)
	}
}

func TestPackageRootCancelled(t *testing.T) {
	root := build(t, map[string]string{"Cargo.toml": packageToml})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := PackageRoot(ctx, root, root); !errors.Is(err, context.Canceled) || got != "" {
		t.Errorf("PackageRoot(cancelled) = %q, %v, want \"\", context.Canceled", got, err)
	}
}

func TestPackageRootStartsNoProcess(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := build(t, map[string]string{"Cargo.toml": "[workspace]\n", "a/Cargo.toml": packageToml, "a/src/x.rs": ""})
	start := filepath.Join(root, "a", "src")
	got, err := PackageRoot(t.Context(), start, root)
	if want := filepath.Join(root, "a"); err != nil || got != want {
		t.Errorf("PackageRoot(%q, %q) = %q, %v, want %q, nil", start, root, got, err, want)
	}
	if got := WorkspaceRoot(filepath.Join(root, "a", "Cargo.toml"), root); got != root {
		t.Errorf("WorkspaceRoot without PATH = %q, want %q", got, root)
	}
}

func TestNearestManifest(t *testing.T) {
	files := map[string]string{"Cargo.toml": "[workspace]\n", "repo/a/Cargo.toml": packageToml, "repo/a/src/x.rs": "", "repo/b/x.rs": "", "repo/c/Cargo.toml/x": ""}
	for _, c := range []struct{ name, dir, top, want string }{
		{"at the folder", "repo/a", "repo", "repo/a/Cargo.toml"},
		{"above the folder", "repo/a/src", "repo", "repo/a/Cargo.toml"},
		{"not above top", "repo/b", "repo", "-"},
		{"at top", "repo/b", ".", "Cargo.toml"},
		{"a folder named Cargo.toml is no manifest", "repo/c", "repo", "-"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := build(t, files)
			dir, top := join(root, c.dir), join(root, c.top)
			got, ok := NearestManifest(dir, top)
			if want := join(root, c.want); got != want || ok != (want != "") {
				t.Errorf("NearestManifest(%q, %q) = %q, %t, want %q, %t", dir, top, got, ok, want, want != "")
			}
		})
	}
	t.Run("a relative folder gives an absolute path", func(t *testing.T) {
		root := build(t, files)
		t.Chdir(filepath.Join(root, "repo", "a"))
		got, ok := NearestManifest("src", root)
		if !ok || !filepath.IsAbs(got) {
			t.Errorf("NearestManifest(\"src\", %q) = %q, %t, want an absolute path", root, got, ok)
		}
	})
}

func TestWorkspaceRoot(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		pkg   string // the folder of the manifest asked for
		top   string
		want  string
	}{
		{"single package", map[string]string{"a/Cargo.toml": packageToml}, "a", ".", "a"},
		{"its own workspace", map[string]string{"Cargo.toml": "[workspace]\n", "a/Cargo.toml": packageToml + "[workspace]\n"}, "a", ".", "a"},
		{"member", map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"crates/*\"]\n", "crates/a/Cargo.toml": packageToml}, "crates/a", ".", "."},
		{"excluded crate", map[string]string{"Cargo.toml": "[workspace]\nexclude = [\"old\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "old/a"},
		{"exclude is no name prefix", map[string]string{"Cargo.toml": "[workspace]\nexclude = [\"old\"]\n", "older/Cargo.toml": packageToml}, "older", ".", "."},
		{"a listed member beats exclude", map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"old/a\"]\nexclude = [\"old\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "."},
		{"a member glob does not beat exclude", map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"old/*\"]\nexclude = [\"old\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "old/a"},
		{"named by neither list", map[string]string{"Cargo.toml": "[workspace]\n", "other/Cargo.toml": packageToml}, "other", ".", "."},
		{"below a listed member beats exclude", map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"old/a\"]\nexclude = [\"old\"]\n", "old/a/b/Cargo.toml": packageToml}, "old/a/b", ".", "."},
		{"a member glob beside an excluded crate", map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"old/*\"]\nexclude = [\"old/a\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "old/a"},
		{"an exclude glob matches nothing", map[string]string{"Cargo.toml": "[workspace]\nexclude = [\"old/*\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "."},
		{"exclude with dot parts and a slash", map[string]string{"Cargo.toml": "[workspace]\nexclude = [\"./old/./a/\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "old/a"},
		{"a member with a dot part and a slash", map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"./old/a/\"]\nexclude = [\"old\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "."},
		{"an exclude with .. matches nothing", map[string]string{"Cargo.toml": "[workspace]\nexclude = [\"other/../old\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "."},
		{"a member with .. matches nothing", map[string]string{"Cargo.toml": "[workspace]\nmembers = [\"other/../old/a\"]\nexclude = [\"old\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "old/a"},
		{"an empty exclude covers everything", map[string]string{"Cargo.toml": "[workspace]\nexclude = [\"\"]\n", "old/a/Cargo.toml": packageToml}, "old/a", ".", "old/a"},
		{"excluded below, taken above", map[string]string{"Cargo.toml": "[workspace]\n", "sub/Cargo.toml": "[workspace]\nexclude = [\"a\"]\n", "sub/a/Cargo.toml": packageToml}, "sub/a", ".", "."},
		{"nested workspace", map[string]string{"Cargo.toml": "[workspace]\n", "n/Cargo.toml": "[workspace]\n", "n/a/Cargo.toml": packageToml}, "n/a", ".", "n"},
		{"package.workspace", map[string]string{"root/Cargo.toml": "[workspace]\n", "a/Cargo.toml": packageToml + "workspace = \"../root\"\n", "Cargo.toml": "[workspace]\n"}, "a", ".", "root"},
		{"a pointer above is followed", map[string]string{"Cargo.toml": "[workspace]\n", "a/Cargo.toml": packageToml + "workspace = \"../root\"\n", "a/b/Cargo.toml": packageToml}, "a/b", ".", "root"},
		{"the old table name has a pointer", map[string]string{"a/Cargo.toml": "[project]\nworkspace = \"../root\"\n"}, "a", ".", "root"},
		{"the old table name above has a pointer", map[string]string{"a/Cargo.toml": "[project]\nworkspace = \"../root\"\n", "a/b/Cargo.toml": packageToml}, "a/b", ".", "root"},
		{"a pointer with dot parts", map[string]string{"a/Cargo.toml": packageToml + "workspace = \"./../root/.\"\n"}, "a", ".", "root"},
		{"two dots inside a name are a name", map[string]string{"Cargo.toml": "[workspace]\nexclude = [\"a..b\"]\n", "a..b/x/Cargo.toml": packageToml}, "a..b/x", ".", "a..b/x"},
		{"not above top", map[string]string{"Cargo.toml": "[workspace]\n", "repo/a/Cargo.toml": packageToml}, "repo/a", "repo", "repo/a"},
		{"a broken manifest above is passed", map[string]string{"Cargo.toml": "[workspace]\n", "a/Cargo.toml": "[", "a/b/Cargo.toml": packageToml}, "a/b", ".", "."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := build(t, c.files)
			manifest, top := filepath.Join(join(root, c.pkg), "Cargo.toml"), join(root, c.top)
			if got, want := WorkspaceRoot(manifest, top), join(root, c.want); got != want {
				t.Errorf("WorkspaceRoot(%q, %q) = %q, want %q", manifest, top, got, want)
			}
		})
	}
}

func TestWorkspaceRootAbsoluteEntries(t *testing.T) {
	for _, c := range []struct{ name, key, want string }{
		{"an absolute exclude", "exclude", "old/a"},
		{"an absolute member beats exclude", "members", "."},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := build(t, map[string]string{"old/a/Cargo.toml": packageToml})
			// a literal TOML string: a Windows path holds backslashes
			text := "[workspace]\n" + c.key + " = ['" + join(root, "old/a") + "']\n"
			if c.key == "members" {
				text += "exclude = [\"old\"]\n"
			}
			if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			manifest := join(root, "old/a/Cargo.toml")
			if got, want := WorkspaceRoot(manifest, root), join(root, c.want); got != want {
				t.Errorf("WorkspaceRoot(%q, %q) with %q = %q, want %q", manifest, root, text, got, want)
			}
		})
	}
}

func TestWorkspaceRootAbsolutePointer(t *testing.T) {
	for _, c := range []struct{ name, suffix string }{
		{"absolute", ""},
		{"absolute with a dot part", "/."},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := build(t, map[string]string{"a/Cargo.toml": packageToml})
			// a literal TOML string: a Windows path holds backslashes
			text := packageToml + "workspace = '" + join(root, "root") + c.suffix + "'\n"
			manifest := join(root, "a/Cargo.toml")
			if err := os.WriteFile(manifest, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			if got, want := WorkspaceRoot(manifest, root), join(root, "root"); got != want {
				t.Errorf("WorkspaceRoot(%q, %q) with %q = %q, want %q", manifest, root, text, got, want)
			}
		})
	}
}

func TestInBuildFolder(t *testing.T) {
	files := map[string]string{
		"Cargo.toml": "[workspace]\n", "member/Cargo.toml": packageToml,
		"target/debug/x.rs": "", "src/target/mod.rs": "", "member/target/x.rs": "",
		"repo/Cargo.toml":  packageToml,
		"odd/Cargo.toml/x": "",
	}
	for _, c := range []struct {
		name, path, top string
		want            bool
	}{
		{"build output", "target/debug/x.rs", ".", true},
		{"a module named target", "src/target/mod.rs", ".", false},
		{"a member's own target", "member/target/x.rs", ".", true},
		{"a file that does not exist yet", "target/release/build/y.rs", ".", true},
		{"a file named target", "member/target", ".", false},
		{"ordinary source", "src/lib.rs", ".", false},
		{"beside a folder named Cargo.toml", "odd/target/x.rs", ".", false},
		{"a project inside a target folder", "target/fixture/src/lib.rs", "target/fixture", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := build(t, files)
			path, top := join(root, c.path), join(root, c.top)
			if c.top != "." {
				if err := os.MkdirAll(top, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if got := InBuildFolder(path, top); got != c.want {
				t.Errorf("InBuildFolder(%q, %q) = %t, want %t", path, top, got, c.want)
			}
		})
	}
}

// Manifests reads each Cargo.toml once: what changes on disk after the first read is not seen.
func TestManifestsReadOnce(t *testing.T) {
	root := build(t, map[string]string{
		"Cargo.toml":   "[workspace]\nmembers = [\"*\"]\n",
		"a/Cargo.toml": packageToml,
		"b/Cargo.toml": packageToml,
	})
	var cache Manifests
	if got := cache.WorkspaceRoot(join(root, "a/Cargo.toml"), root); got != root {
		t.Fatalf("WorkspaceRoot(a) = %s, want %s", got, root)
	}
	if err := os.WriteFile(join(root, "Cargo.toml"), []byte(packageToml), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := cache.WorkspaceRoot(join(root, "b/Cargo.toml"), root); got != root {
		t.Errorf("WorkspaceRoot(b) = %s after the root manifest changed, want %s: it was read before", got, root)
	}
	if got := WorkspaceRoot(join(root, "b/Cargo.toml"), root); got != join(root, "b") {
		t.Errorf("a new WorkspaceRoot(b) = %s, want %s", got, join(root, "b"))
	}
}

// Vendored: the nearest Cargo.toml has the checksum file of `cargo vendor` beside it and is not the
// one at top.
func TestVendored(t *testing.T) {
	files := map[string]string{
		"Cargo.toml": packageToml, "src/lib.rs": "",
		"third_party/a/Cargo.toml": packageToml, "third_party/a/.cargo-checksum.json": "{}", "third_party/a/src/x/y.rs": "",
		"third_party/a/inner/Cargo.toml": packageToml, "third_party/a/inner/src/lib.rs": "",
		"plain/.cargo-checksum.json": "{}", "plain/b/Cargo.toml": packageToml, "plain/b/src/lib.rs": "",
		"odd/Cargo.toml": packageToml, "odd/.cargo-checksum.json/x": "", "odd/src/lib.rs": "",
	}
	for _, c := range []struct {
		name, path, top string
		want            bool
	}{
		{"a file of the crate", "third_party/a/src/x/y.rs", ".", true},
		{"a manifest of the crate", "third_party/a/Cargo.toml", ".", true},
		{"a package below it without the file", "third_party/a/inner/src/lib.rs", ".", false},
		{"the project", "src/lib.rs", ".", false},
		{"the file above the manifest", "plain/b/src/lib.rs", ".", false},
		{"a folder of that name", "odd/src/lib.rs", ".", false},
		{"a manifest above top", "third_party/a/src/x/y.rs", "third_party/a/src", false},
		{"a file of the crate at top", "third_party/a/src/x/y.rs", "third_party/a", false},
		{"the manifest at top", "third_party/a/Cargo.toml", "third_party/a", false},
		{"a crate below top that is a crate itself", "third_party/a/inner/src/lib.rs", "third_party/a", false},
		{"without Git", "third_party/a/src/x/y.rs", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := build(t, files)
			path, top := join(root, c.path), ""
			if c.top != "" {
				top = join(root, c.top)
			}
			if got := Vendored(path, top); got != c.want {
				t.Errorf("Vendored(%q, %q) = %t, want %t", path, top, got, c.want)
			}
		})
	}
	t.Run("top spelled through a link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symbolic links")
		}
		root := build(t, files)
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(join(root, "third_party/a"), link); err != nil {
			t.Fatal(err)
		}
		path := join(root, "third_party/a/src/x/y.rs")
		if Vendored(path, link) {
			t.Errorf("Vendored(%q, %q) = true, want false", path, link)
		}
	})
}
