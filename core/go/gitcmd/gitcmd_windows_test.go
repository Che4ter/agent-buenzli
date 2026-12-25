package gitcmd

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestCommitsDriveLetter(t *testing.T) {
	in := `cd x && git -C 'C:\y' commit`
	want := []Invocation{{Dir: `C:\y`}}
	if diff := cmp.Diff(want, Commits(in)); diff != "" {
		t.Errorf("Commits(%q) mismatch (-want +got):\n%s", in, diff)
	}
}
