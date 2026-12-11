package fileio

import (
	"os"
	"path"
	"runtime"
	"strings"
)

// IsFile reports whether p is a regular file after following links; any error is false.
func IsFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// IsDir reports whether p is a directory after following links; any error is false.
func IsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// Within reports whether p lies inside root, lexically: both are cleaned first, and p is inside root
// when it equals root or lies below it. On Windows the whole path compares case-insensitively (NTFS) and "/" and
// "\" are alike (Claude Code hands the project dir with "/" and a payload with "\"). The fold is
// strings.ToLower: locale-specific folding and 8.3 short names are not handled. A UNC path is
// cleaned like a rooted path (leading slashes collapse), which is enough for containment.
func Within(root, p string) bool { return withinOS(runtime.GOOS, root, p) }

// withinOS is Within for a named GOOS, so the Windows rules run in a test on any host.
func withinOS(goos, root, p string) bool {
	rv, rr := cleanFor(goos, root)
	pv, pr := cleanFor(goos, p)
	if rv != pv {
		return false
	}
	if pr == rr {
		return true
	}
	return strings.HasPrefix(pr, strings.TrimRight(rr, "/")+"/")
}

// cleanFor is the cleaned, slash-separated p; on Windows lower-cased, with the drive letter split off.
func cleanFor(goos, p string) (volume, rest string) {
	if goos == "windows" {
		p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
		if len(p) >= 2 && p[1] == ':' {
			volume, p = p[:2], p[2:]
		}
	}
	return volume, path.Clean(p)
}
