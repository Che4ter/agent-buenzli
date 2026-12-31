package lintsetup

import (
	stdcmp "cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/core/go/toolrun"
	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// ageMinor is the first cargo 1.x that reads registry.global-min-publish-age. An older one
	// does not fail on the key: 1.98 and 1.99 warn that they ignore it, older ones say nothing.
	ageMinor = 100
	// versionTimeout bounds `cargo --version` (unit: time.Duration).
	versionTimeout = 3 * time.Second
)

// minPublishAge is the item rust.min_publish_age: a cargo that reads
// registry.global-min-publish-age (1.100) and no configuration of the project that sets an age.
// It is one offer for the repository, keyed by the Git root (without Git: the workspace): cargo
// reads its configuration upwards, so a file there counts for every workspace below. A key in the
// configuration of any one workspace ends the question too. A configuration outside the repository,
// in the user's cargo home or above the Git root, does not count: it protects no teammate. One
// inside it counts, also where its folder is the cargo home.
func (d detectors) minPublishAge(ctx context.Context, p setup.Probe) (setup.Result, error) {
	ctx, cancel := beforeDeadline(ctx)
	defer cancel()
	roots, err := workspaces(ctx, p)
	if err != nil || len(roots) == 0 {
		return setup.Result{}, err
	}
	for _, ws := range roots {
		// A key that is set and a configuration that cannot be told both end the question.
		set, err := ageSet(ws, p.Top)
		if err != nil {
			logSkip(ctx, p.ItemID, ws, err.Error())
		}
		if set || err != nil {
			return setup.Result{}, nil
		}
	}
	root := stdcmp.Or(p.Top, roots[0])
	reads, err := d.readsAge(ctx, root)
	if err != nil {
		logSkip(ctx, p.ItemID, root, err.Error())
		return setup.Result{}, ctx.Err()
	}
	if !reads {
		return setup.Result{}, nil
	}
	vars := map[string]string{"workspace": setup.Names(root), "workspaces": list(below(root, roots))}
	return setup.Result{Missing: true, Root: root, Vars: vars}, nil
}

// below is the folders dirs as paths from root, "." for root itself; one that is not below it
// stays as it is.
func below(root string, dirs []string) []string {
	out := make([]string, len(dirs))
	for i, dir := range dirs {
		rel, ok := project.Rel(root, dir)
		if !ok {
			rel = dir
		}
		out[i] = rel
	}
	return out
}

// readsAge reports whether the cargo of the folder dir reads the key.
func (d detectors) readsAge(ctx context.Context, dir string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := d.run(ctx, toolrun.Call{Dir: dir, Name: "cargo", Args: []string{"--version"}, MaxOut: 4096})
	if err != nil {
		return false, fmt.Errorf("cargo --version: %w", err)
	}
	if out.Code != 0 {
		_, line := cargoproj.Classify(string(out.Stderr))
		return false, fmt.Errorf("cargo --version: %s: %s", out.Status, line)
	}
	// "cargo 1.100.1 (3acc79c0c 2026-11-05)", "cargo 1.101.0-nightly (…)"
	fields := strings.Fields(string(out.Stdout))
	if len(fields) >= 2 && fields[0] == "cargo" {
		major, rest, _ := strings.Cut(fields[1], ".")
		minor, _, _ := strings.Cut(rest, ".")
		x, errMajor := strconv.Atoi(major)
		y, errMinor := strconv.Atoi(minor)
		if errMajor == nil && errMinor == nil {
			return x > 1 || (x == 1 && y >= ageMinor), nil
		}
	}
	return false, errors.New("cargo --version: no version in its output")
}

// ageSet reports whether a .cargo configuration from the folder ws up to top (without Git: of ws
// alone) sets a publish age. In each folder cargo reads "config" when it is there, else
// "config.toml".
func ageSet(ws, top string) (bool, error) {
	isTop := project.SameDir(top)
	for dir := ws; ; dir = filepath.Dir(dir) {
		set, err := folderSetsAge(filepath.Join(dir, ".cargo"))
		if err != nil || set {
			return set, err
		}
		if top == "" || isTop(dir) || filepath.Dir(dir) == dir {
			return false, nil
		}
	}
}

// folderSetsAge is ageSet for the configuration of one .cargo folder. The key of all registries and
// the one of crates.io count. A file without them that includes others cannot be told: they are not
// read.
func folderSetsAge(folder string) (bool, error) {
	for _, name := range []string{"config", "config.toml"} {
		file := filepath.Join(folder, name)
		if _, err := os.Stat(file); err != nil {
			if fileio.IsNotExist(err, file) || fileio.IsNotDir(err, file) {
				continue
			}
			return false, err
		}
		m, err := readTOML(file)
		if err != nil {
			return false, err
		}
		_, all := table(m, "registry")["global-min-publish-age"]
		_, cratesIO := table(table(m, "registries"), "crates-io")["min-publish-age"]
		if all || cratesIO {
			return true, nil
		}
		if _, ok := m["include"]; ok {
			return false, fmt.Errorf("%s: cannot tell, it includes other files", file)
		}
		return false, nil
	}
	return false, nil
}
