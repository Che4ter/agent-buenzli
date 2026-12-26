// Package buildinputs is for tests that build the buenzli binary in a child process: it lets go test
// see the sources, so that its cache does not answer for a binary built from older ones.
//
// go test repeats a cached result while the test's own packages and the files it opened are
// unchanged. What a child process reads, such as go build, it does not see.
package buildinputs

import (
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
			if err != nil {
				if path == top {
					return err
				}
				// Mostly the output of another suite that removes it at this moment (Windows then says
				// "in use" or "access denied"). A source folder that cannot be read fails the build.
				return nil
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
