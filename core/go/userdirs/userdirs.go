// Package userdirs finds the user's home, state and cache folders.
package userdirs

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// Home is the current user's home: $HOME, else
// os.UserHomeDir (USERPROFILE on Windows), else the account database. "" when none is known.
func Home() string {
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// Expand replaces a leading "~" or "~/" with Home (for the current user).
func Expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home := Home(); home != "" {
			return home + p[1:]
		}
	}
	return p
}

// AbsHome is Home when it is an absolute path; ok is false when no such home is known, so that no
// caller builds a path below the working folder.
func AbsHome() (dir string, ok bool) {
	if home := Home(); filepath.IsAbs(home) {
		return home, true
	}
	return "", false
}

// State is the user's state folder: $XDG_STATE_HOME, else ~/.local/state. A relative value is
// ignored (XDG Base Directory Specification, "Basics"). ok is false when no home is known.
func State() (dir string, ok bool) { return xdg("XDG_STATE_HOME", ".local", "state") }

// Cache is the user's cache folder: $XDG_CACHE_HOME, else ~/.cache, under the rules of State.
func Cache() (dir string, ok bool) { return xdg("XDG_CACHE_HOME", ".cache") }

func xdg(env string, def ...string) (string, bool) {
	if dir := os.Getenv(env); filepath.IsAbs(dir) {
		return dir, true
	}
	home, ok := AbsHome()
	if !ok {
		return "", false
	}
	return filepath.Join(append([]string{home}, def...)...), true
}
