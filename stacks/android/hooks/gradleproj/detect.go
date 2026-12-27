// Package gradleproj tells whether a folder belongs to an Android project.
package gradleproj

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// maxFile is the most a Gradle file may hold, in bytes, to be read.
const maxFile = 1 << 20

// androidPlugin finds the Android Gradle plugin in a build file or a version catalogue, outside a
// line comment: one of its plugin ids, the classpath of an older build, or its library in a
// catalogue. A build file that only compiles against the library builds a Gradle plugin, no app.
var androidPlugin = regexp.MustCompile(`(?m)^(?:[^/#\n]|:/+|/[^/\n])*(?:` +
	`["']com\.android\.(?:application|library|test|dynamic-feature|kotlin\.multiplatform\.library)["':]` +
	`|\bclasspath\s*\(?\s*["']com\.android\.tools\.build:gradle:` +
	`|=\s*["']com\.android\.tools\.build:gradle["':]` +
	`|\bgroup\s*=\s*["']com\.android\.tools\.build["']\s*,\s*name\s*=\s*["']gradle["'])`)

// buildFiles are the files at the root of a build that may name the plugin, the likeliest first.
var buildFiles = []string{
	"gradle/*.versions.toml", "build.gradle.kts", "build.gradle", "settings.gradle.kts", "settings.gradle",
	"*/build.gradle.kts", "*/build.gradle",
}

// ProjectRoot is the stack detector `android.project_root`: the nearest folder at or above start,
// not above top (bounds as in project.Ancestors), that holds a settings.gradle.kts or
// settings.gradle and names the Android Gradle plugin in a file at the root of the build: the
// settings or build file, a version catalogue of gradle/, or the build file of a folder right
// below. A build without that plugin is passed over, so an included build (build-logic) leads to
// the project around it. A file that cannot be read is an error when no root was found.
func ProjectRoot(ctx context.Context, start, top string) (string, error) {
	var firstErr error
	for dir := range project.Ancestors(start, top) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !fileio.IsFile(filepath.Join(dir, "settings.gradle.kts")) && !fileio.IsFile(filepath.Join(dir, "settings.gradle")) {
			continue
		}
		found, err := namesAndroid(dir)
		if found {
			return dir, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return "", firstErr
}

// namesAndroid reports whether a file at the root of the build in dir names the plugin; the error
// is the first of a file that could not be read.
func namesAndroid(dir string) (bool, error) {
	var firstErr error
	for _, pattern := range buildFiles {
		// os.DirFS, since a "[" in the path of dir would be read as a part of the pattern. The error
		// of Glob is one of the pattern, never of a folder.
		names, _ := fs.Glob(os.DirFS(dir), pattern)
		for _, name := range names {
			text, err := fileio.Read(filepath.Join(dir, filepath.FromSlash(name)), maxFile)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if bytes.Contains(text, []byte("com.android.")) && androidPlugin.Match(text) {
				return true, nil
			}
		}
	}
	return false, firstErr
}
