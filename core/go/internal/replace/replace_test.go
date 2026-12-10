package replace

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

// Many writers replace one file at the same moment (two hooks of a session do): every rename ends
// without an error and the file is one complete write. On Windows this fails without the retry
// (ERROR_ACCESS_DENIED from a rename racing another rename).
func TestConcurrentReplacesAllSucceed(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	var wg sync.WaitGroup
	for w := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				tmp := filepath.Join(dir, "tmp-"+strconv.Itoa(w)+"-"+strconv.Itoa(i))
				if err := os.WriteFile(tmp, []byte("complete\n"), 0o600); err != nil {
					t.Error(err)
					return
				}
				if err := File(tmp, target); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if data, err := os.ReadFile(target); err != nil || string(data) != "complete\n" {
		t.Errorf("target %q, %v", data, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("%d files left, want only the target", len(entries))
	}
}
