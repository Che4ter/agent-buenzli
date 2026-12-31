package rulecompare

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestMainRefusesARootThatIsNoFolder(t *testing.T) {
	var out, errb bytes.Buffer
	args := []string{"compare", "--root", filepath.Join(t.TempDir(), "typo")}
	if code := Main(t.Context(), args, &out, &errb); code != 2 || out.Len() != 0 || !strings.Contains(errb.String(), "not a folder") {
		t.Errorf("Main(%q) = %d, stdout %q, stderr %q; want 2 and the reason", args, code, out.String(), errb.String())
	}
}
