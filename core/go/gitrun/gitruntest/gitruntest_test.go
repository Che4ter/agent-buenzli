package gitruntest

import (
	"os"
	"testing"
)

func TestLeaveHookRepository(t *testing.T) {
	for _, name := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_LITERAL_PATHSPECS"} {
		t.Setenv(name, "x")
	}
	for name, value := range map[string]string{"GIT_AUTHOR_NAME": "demo", "GIT_CONFIG_PARAMETERS": "'a.b=c'"} {
		t.Setenv(name, value)
	}
	LeaveHookRepository()
	for _, name := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_LITERAL_PATHSPECS"} {
		if value, ok := os.LookupEnv(name); ok {
			t.Errorf("%s = %q, want unset", name, value)
		}
	}
	for name, want := range map[string]string{"GIT_AUTHOR_NAME": "demo", "GIT_CONFIG_PARAMETERS": "'a.b=c'"} {
		if got := os.Getenv(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}
