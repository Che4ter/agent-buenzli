//go:build !linux && !darwin

package replace

import "testing"

func limitFileSize(t *testing.T, _ uint64) {
	t.Helper()
	t.Skip("no file size limit on this system")
}
