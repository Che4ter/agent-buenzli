package lintsetup

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/internal/rusttest"
)

const age = "[registry]\nglobal-min-publish-age = \"3 days\"\n"

func TestMinPublishAge(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		files   map[string]string // beside ws/Cargo.toml
		missing bool
	}{
		{"1.99.0", "1.99.0", nil, false},
		{"1.100.0", "1.100.0", nil, true},
		{"1.101.0-nightly", "1.101.0-nightly", nil, true},
		{"2.0.0", "2.0.0", nil, true},
		{"no cargo", "", nil, false},
		{"an unreadable version", "something", nil, false},
		{"key in the workspace", "1.100.0", map[string]string{"ws/.cargo/config.toml": age}, false},
		{"key at the Git root", "1.100.0", map[string]string{".cargo/config.toml": age}, false},
		{"dotted key", "1.100.0", map[string]string{".cargo/config.toml": "registry.global-min-publish-age = \"3 days\"\n"}, false},
		{"a plain number", "1.100.0", map[string]string{"ws/.cargo/config.toml": "[registry]\nglobal-min-publish-age = 3\n"}, false},
		{"old file name", "1.100.0", map[string]string{"ws/.cargo/config": age}, false},
		{"old file name wins", "1.100.0", map[string]string{"ws/.cargo/config": "[term]\n", "ws/.cargo/config.toml": age}, true},
		{"old file name holds the key", "1.100.0", map[string]string{"ws/.cargo/config": age, "ws/.cargo/config.toml": "[term]\n"}, false},
		{"other keys only", "1.100.0", map[string]string{".cargo/config.toml": "[registry]\ndefault = \"x\"\n"}, true},
		{"key below the workspace", "1.100.0", map[string]string{"ws/a/.cargo/config.toml": age}, true},
		{"key of the crates.io registry", "1.100.0", map[string]string{"ws/.cargo/config.toml": "[registries.crates-io]\nmin-publish-age = \"3 days\"\n"}, false},
		{"key of another registry", "1.100.0", map[string]string{"ws/.cargo/config.toml": "[registries.other]\nmin-publish-age = \"3 days\"\n"}, true},
		{"a file that includes another", "1.100.0", map[string]string{".cargo/config.toml": "include = [\"a.toml\"]\n", ".cargo/a.toml": "[term]\n"}, false},
		{"include beside the key", "1.100.0", map[string]string{".cargo/config.toml": "include = [\"a.toml\"]\n" + age}, false},
		{".cargo is a file", "1.100.0", map[string]string{".cargo": ""}, true},
		// what cargo refuses is "could not tell", never "missing"
		{"unreadable TOML", "1.100.0", map[string]string{".cargo/config.toml": "[registry\n"}, false},
		{"a configuration over the size cap", "1.100.0", map[string]string{".cargo/config.toml": "[term]\n#" + strings.Repeat("x", setup.MaxFileBytes)}, false},
		{"config is a folder", "1.100.0", map[string]string{".cargo/config.toml/x": ""}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"ws/Cargo.toml": wsManifest, "ws/a/Cargo.toml": pkgManifest}
			for k, v := range tc.files {
				files[k] = v
			}
			root := gitRepo(t, files)
			t.Setenv("CARGO_HOME", t.TempDir())
			d := detectors{run: (&fakeCargo{version: tc.version}).run}
			res, err := d.minPublishAge(t.Context(), probe(root))
			want := setup.Result{}
			if tc.missing {
				want = setup.Result{Missing: true, Root: root, Vars: map[string]string{"workspace": root, "workspaces": "ws"}}
			}
			if err != nil || !cmp.Equal(res, want) {
				t.Errorf("minPublishAge(%v, cargo %q) = %+v, %v; want %+v", tc.files, tc.version, res, err, want)
			}
		})
	}
}

// A key in a configuration inside the repository is set, also where its folder is the cargo home;
// a cargo home and a file outside the repository protect no teammate.
func TestMinPublishAgeOutsideTheProject(t *testing.T) {
	for _, tc := range []struct{ name, cargoHome string }{{"CARGO_HOME unset", ""}, {"CARGO_HOME set", ".cargo"}} {
		t.Run("the cargo home inside the repository, "+tc.name, func(t *testing.T) {
			root := gitRepo(t, map[string]string{"Cargo.toml": pkgManifest, ".cargo/config.toml": age})
			t.Setenv("HOME", root) // a dotfiles repository: the Git root is the home folder
			t.Setenv("CARGO_HOME", "")
			if tc.cargoHome != "" {
				t.Setenv("HOME", t.TempDir())
				t.Setenv("CARGO_HOME", filepath.Join(root, tc.cargoHome))
			}
			d := detectors{run: (&fakeCargo{version: "1.100.0"}).run}
			res, err := d.minPublishAge(t.Context(), probe(root))
			if err != nil || res.Missing {
				t.Errorf("minPublishAge(key in the cargo home) = %+v, %v; want not missing", res, err)
			}
		})
	}
	t.Run("the cargo home outside the repository", func(t *testing.T) {
		root := gitRepo(t, map[string]string{"Cargo.toml": pkgManifest})
		home := build(t, map[string]string{"config.toml": age})
		t.Setenv("CARGO_HOME", home)
		d := detectors{run: (&fakeCargo{version: "1.100.0"}).run}
		res, err := d.minPublishAge(t.Context(), probe(root))
		if err != nil || !res.Missing {
			t.Errorf("minPublishAge(key in a cargo home outside) = %+v, %v; want missing", res, err)
		}
	})
	t.Run("above the Git root", func(t *testing.T) {
		above := build(t, map[string]string{".cargo/config.toml": age})
		root := filepath.Join(above, "repo")
		write(t, filepath.Join(root, "Cargo.toml"), pkgManifest)
		rusttest.Git(t, root, "init", "-q")
		rusttest.Git(t, root, "add", "-A")
		d := detectors{run: (&fakeCargo{version: "1.100.0"}).run}
		res, err := d.minPublishAge(t.Context(), probe(root))
		if err != nil || !res.Missing {
			t.Errorf("minPublishAge = %+v, %v; want missing", res, err)
		}
	})
	t.Run("without Git only the workspace", func(t *testing.T) {
		above := build(t, map[string]string{".cargo/config.toml": age, "p/Cargo.toml": pkgManifest})
		p := filepath.Join(above, "p")
		d := detectors{run: (&fakeCargo{version: "1.100.0"}).run}
		res, err := d.minPublishAge(t.Context(), setup.Probe{Start: p, StackRoots: map[string]string{"rust": p}})
		if err != nil || !res.Missing || res.Root != p {
			t.Errorf("minPublishAge = %+v, %v; want missing at %s", res, err, p)
		}
	})
}

// The age is one question for the repository, at its Git root, where cargo finds the configuration
// for every folder; cargo is asked once, there.
func TestMinPublishAgeOfTheRepository(t *testing.T) {
	for _, tc := range []struct {
		name    string
		extra   map[string]string
		missing bool
	}{
		{"no configuration", nil, true},
		{"the key in one workspace of two", map[string]string{"b/.cargo/config.toml": age}, false},
		{"the key in the other workspace", map[string]string{"a/.cargo/config.toml": age}, false},
		{"an unreadable file beside a set key", map[string]string{"a/.cargo/config.toml": "[x\n", "b/.cargo/config.toml": age}, false},
		{"an unreadable file and no key", map[string]string{"a/.cargo/config.toml": "[x\n"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"a/Cargo.toml": pkgManifest, "b/Cargo.toml": pkgManifest}
			for k, v := range tc.extra {
				files[k] = v
			}
			root := gitRepo(t, files)
			t.Setenv("CARGO_HOME", t.TempDir())
			f := &fakeCargo{version: "1.100.0"}
			p := probe(root)
			p.Declined = func(_, r string) bool { return r == root }
			res, err := detectors{run: f.run}.minPublishAge(t.Context(), p)
			want, asked := setup.Result{}, []string(nil)
			if tc.missing {
				want, asked = setup.Result{Missing: true, Root: root, Vars: map[string]string{"workspace": root, "workspaces": "a, b"}}, []string{root}
			}
			if err != nil || !cmp.Equal(res, want) || !cmp.Equal(f.versionsIn, asked) {
				t.Errorf("minPublishAge = %+v, %v with cargo asked in %q; want %+v, asked in %q", res, err, f.versionsIn, want, asked)
			}
		})
	}
}

// The offer names the folders to run cargo in, relative to the Git root: cargo finds no
// Cargo.toml from the root of a repository whose crates are all below it.
func TestMinPublishAgeNamesTheWorkspaces(t *testing.T) {
	for _, tc := range []struct {
		name      string
		manifests []string
		want      string
	}{
		{"a crate at the Git root", []string{"Cargo.toml"}, "."},
		{"the only crate below the root", []string{"back end/Cargo.toml"}, "back end"},
		{"two workspaces", []string{"tools/gen/Cargo.toml", "app/Cargo.toml"}, "app, tools/gen"},
		{"braces in a folder name", []string{"{x}/Cargo.toml"}, "{{x}}"},
		{"more than a var lists", []string{"a/Cargo.toml", "b/Cargo.toml", "c/Cargo.toml", "d/Cargo.toml", "e/Cargo.toml", "f/Cargo.toml", "g/Cargo.toml"}, "a, b, c, d, e and 2 more"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{}
			for _, m := range tc.manifests {
				files[m] = pkgManifest
			}
			root := gitRepo(t, files)
			t.Setenv("CARGO_HOME", t.TempDir())
			res, err := detectors{run: (&fakeCargo{version: "1.100.0"}).run}.minPublishAge(t.Context(), probe(root))
			if got := res.Vars["workspaces"]; err != nil || got != tc.want {
				t.Errorf("minPublishAge(%q) var workspaces = %q, %v; want %q", tc.manifests, got, err, tc.want)
			}
		})
	}
}

// A public fork keeps the checksum file at its Git root: the age item looks at it.
func TestMinPublishAgeAtTheGitRootWithChecksum(t *testing.T) {
	root := gitRepo(t, map[string]string{"Cargo.toml": pkgManifest, ".cargo-checksum.json": "{}"})
	t.Setenv("CARGO_HOME", t.TempDir())
	d := detectors{run: (&fakeCargo{version: "1.100.0"}).run}
	res, err := d.minPublishAge(t.Context(), probe(root))
	if err != nil || !res.Missing || res.Root != root {
		t.Errorf("minPublishAge = %+v, %v; want missing at %s", res, err, root)
	}
}

// A configuration that cannot be looked at is "could not tell", never "missing".
func TestMinPublishAgeStatError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links")
	}
	root := gitRepo(t, map[string]string{"Cargo.toml": pkgManifest, ".cargo/x": ""})
	link := filepath.Join(root, ".cargo", "config")
	if err := os.Symlink("config", link); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, ".cargo", "config.toml"), "[term]\n")
	t.Setenv("CARGO_HOME", t.TempDir())
	res, err := detectors{run: (&fakeCargo{version: "1.100.0"}).run}.minPublishAge(t.Context(), probe(root))
	if err != nil || res.Missing {
		t.Errorf("minPublishAge(config is a link to itself) = %+v, %v; want not missing", res, err)
	}
}

func TestMinPublishAgeWithoutRust(t *testing.T) {
	root := gitRepo(t, map[string]string{"main.go": "package main\n"})
	f := &fakeCargo{version: "1.100.0"}
	res, err := detectors{run: f.run}.minPublishAge(t.Context(), probe(root))
	if err != nil || res.Missing || f.versionsIn != nil {
		t.Errorf("minPublishAge(no Cargo.toml) = %+v, %v with cargo asked in %q; want nothing, not asked", res, err, f.versionsIn)
	}
}

// A folder that is not below the root is named as it is, never left out or empty.
func TestBelow(t *testing.T) {
	root, other := build(t, map[string]string{"a b/Cargo.toml": pkgManifest}), build(t, nil)
	got := below(root, []string{root, filepath.Join(root, "a b"), other})
	if diff := cmp.Diff([]string{".", "a b", other}, got); diff != "" {
		t.Errorf("below (-want +got):\n%s", diff)
	}
}
