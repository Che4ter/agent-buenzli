package replace

import (
	"os"
	"path/filepath"
)

// Write replaces dir/name with data: a temp file in dir, mode 0600, renamed over the target with
// File; after a failure the temp file is removed. A missing dir is made with mode 0700 and its
// missing parents with the mode parents (before the umask); an existing folder keeps its mode. On
// Windows the modes carry no permissions.
func Write(dir, name string, data []byte, parents os.FileMode) (err error) {
	if err := os.MkdirAll(filepath.Dir(dir), parents); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*.part")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name()) // cleanup of a temp file after a failure; the original error is what is returned
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close() // the write error is what is returned; a close error adds nothing
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return File(tmp.Name(), filepath.Join(dir, name))
}
