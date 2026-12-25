// Package childenv prepares the environment of a child process.
package childenv

import (
	"path/filepath"
	"runtime"
	"slices"
)

// WithPWD is env with PWD set to dir made absolute, for a child that runs in dir: os/exec sets PWD
// to Dir only for a nil Env (Cmd.environ). env is returned unchanged when it is nil, when dir is
// empty and on Windows, where os/exec never sets PWD. env is not written to.
func WithPWD(env []string, dir string) []string {
	if env == nil || dir == "" || runtime.GOOS == "windows" {
		return env
	}
	pwd, err := filepath.Abs(dir)
	if err != nil {
		return env
	}
	return append(slices.Clip(env), "PWD="+pwd) // the last value of a name wins
}
