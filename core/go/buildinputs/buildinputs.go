// Package buildinputs is for tests that build the buenzli binary in a child process: it lets go test
// see the sources, so that its cache does not answer for a binary built from older ones.
//
// go test repeats a cached result while the test's own packages and the files it opened are
// unchanged. What a child process reads, such as go build, it does not see.
package buildinputs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Read reads the folders that hold the sources of the binary in the repository root, and the state
// of the single files its build reads. go test then compares the names, sizes and times of all
// files in them. Call it from a test, not from TestMain: go test records nothing before m.Run.
func Read(root string) error {
	for _, dir := range []string{"core", "stacks"} {
		// WalkDir opens every folder, which is what go test records.
		top := filepath.Join(root, dir)
		err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
			if path != top && errors.Is(err, fs.ErrNotExist) {
				return nil // removed since its folder was read: another suite's output, no source
			}
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "_build", "deps", "tmp", "node_modules", "__pycache__": // written by other tools, no source
					return filepath.SkipDir
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	for _, file := range []string{"go.mod", "go.sum", "VERSION", "scripts/build-binary"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(file))); err != nil {
			return err
		}
	}
	return nil
}
