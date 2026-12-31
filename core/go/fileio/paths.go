package fileio

import (
	"os"
	"path"
	"path/filepath"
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

// IsRooted reports whether p is a rooted path as on POSIX; a drive path is rooted too, so that a
// refusal of such a path holds on Windows.
func IsRooted(p string) bool { return strings.HasPrefix(p, "/") || filepath.IsAbs(p) }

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

// maxLinks bounds the symlinks Lenient follows (like the kernel's limit).
const maxLinks = 40

// Lenient resolves path without requiring it to exist: symlinks of the existing prefix are followed, the missing tail is appended (with ".." handled lexically). A relative path is
// taken against the working directory; a symlink loop falls back to the cleaned absolute path.
//
// On POSIX the result is kept byte-identical with 0.4.0 output. On Windows a path is walked from its
// volume ("C:" or a UNC share) and both slash forms separate segments. A rooted path without a
// volume (`\dir`) is not absolute there (filepath.IsAbs) and is taken against the working
// directory; the 8.3 short names, junction semantics and case folding of a full Windows resolver
// are not reproduced.
func Lenient(path string) string {
	if path == "" {
		path = "."
	}
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return filepath.Clean(path)
		}
		path = filepath.Join(wd, path)
	}
	path = filepath.FromSlash(path)
	fallback := filepath.Clean(path)
	volume := filepath.VolumeName(path)
	rest := splitPath(path[len(volume):])
	cur := volume + string(filepath.Separator)
	links := 0
	for len(rest) > 0 {
		part := rest[0]
		rest = rest[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		info, err := os.Lstat(next)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		links++
		if links > maxLinks {
			return fallback
		}
		target, err := os.Readlink(next)
		if err != nil {
			cur = next
			continue
		}
		target = filepath.FromSlash(target)
		if filepath.IsAbs(target) {
			volume = filepath.VolumeName(target)
			cur = volume + string(filepath.Separator)
			target = target[len(volume):]
		}
		rest = append(splitPath(target), rest...)
	}
	return cur
}

func splitPath(p string) []string {
	return strings.Split(p, string(filepath.Separator))
}

// Real is path with its symbolic links resolved, to compare what two sources (git, a tool) call a
// file. One that does not exist is resolved as far as its folders do. Unlike Lenient it gives a short
// Windows name its long form, and leaves a relative path relative.
func Real(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	if dir := filepath.Dir(path); dir != path {
		return filepath.Join(Real(dir), filepath.Base(path))
	}
	return path
}
