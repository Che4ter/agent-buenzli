package gitruntest

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

const maxFile = 8 << 20 // bytes; the largest file of a copied folder is a CHANGELOG just over the cap of 4 MiB

// Copies returns a function that puts a copy of the folder build makes at dst, where none of its
// files may be. build runs once, for the first copy: starting Git is what costs time on
// Windows. The files of the copy are writable. Not for parallel tests.
func Copies(build func(tb testing.TB, dir string)) func(tb testing.TB, dst string) {
	var made fstest.MapFS
	return func(tb testing.TB, dst string) {
		tb.Helper()
		if made == nil {
			dir := filepath.Join(tb.TempDir(), "made")
			restore := stopMaintenance(tb)
			build(tb, dir)
			restore()
			made = load(tb, dir)
		}
		if err := os.CopyFS(dst, made); err != nil {
			tb.Fatal(err)
		}
	}
}

// stopMaintenance keeps git from starting its automatic maintenance, which goes on after the commit
// that started it and makes and removes files while the folder is read (git-config(1),
// GIT_CONFIG_COUNT and maintenance.auto). The returned function puts the environment back.
func stopMaintenance(tb testing.TB) (restore func()) {
	tb.Helper()
	n, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT")) // unset or not a number: none
	old := map[string]*string{}
	for name, value := range map[string]string{
		"GIT_CONFIG_COUNT":                    strconv.Itoa(n + 1),
		"GIT_CONFIG_KEY_" + strconv.Itoa(n):   "maintenance.auto",
		"GIT_CONFIG_VALUE_" + strconv.Itoa(n): "false",
	} {
		old[name] = nil
		if was, set := os.LookupEnv(name); set {
			old[name] = &was
		}
		if err := os.Setenv(name, value); err != nil {
			tb.Fatal(err)
		}
	}
	return func() {
		for name, was := range old {
			if was == nil {
				_ = os.Unsetenv(name) // it was set above, so its name is valid
			} else {
				_ = os.Setenv(name, *was) // as above
			}
		}
	}
}

// load reads the files and folders below dir.
func load(tb testing.TB, dir string) fstest.MapFS {
	tb.Helper()
	files := fstest.MapFS{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f := &fstest.MapFile{Mode: info.Mode()}
		if !d.IsDir() {
			f.Data, err = fileio.Read(filepath.Join(dir, filepath.FromSlash(name)), maxFile)
		}
		files[name] = f
		return err
	})
	if err != nil {
		tb.Fatal(err)
	}
	return files
}
