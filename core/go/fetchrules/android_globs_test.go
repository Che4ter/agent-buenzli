package fetchrules

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/globs"
)

// The Android row of the real "Globs per stack" table reaches both Android layouts: the layer as a
// package folder of one module, and the layer as a module folder above src.
func TestAndroidGlobsReachBothLayouts(t *testing.T) {
	table, err := coreGlobs(filepath.Join("..", "..", ".."), []string{"android"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	loaded := func(path string) []string {
		var out []string
		for file, list := range table {
			if slices.ContainsFunc(list, func(g string) bool { return globs.Matches(g, path) }) {
				out = append(out, file)
			}
		}
		slices.Sort(out)
		return out
	}
	layer := []string{"core-fs.md", "core-input.md", "core-structure.md", "core-time.md", "core-writes.md"}
	ui := []string{"core-input.md", "core-structure.md"}
	const pkg = "app/src/main/java/com/x/"
	for _, c := range []struct {
		name          string
		inPkg, module string
		want          []string
	}{
		{"data", pkg + "data/NoteRepository.kt", "core/data/src/main/kotlin/com/x/NoteRepository.kt", layer},
		{"domain", pkg + "domain/Note.kt", "core/domain/src/main/kotlin/com/x/Note.kt", layer},
		{"network", pkg + "data/network/Api.kt", "core/network/src/main/kotlin/com/x/Api.kt", layer},
		{"database", pkg + "data/database/Notes.kt", "core/database/src/main/kotlin/com/x/Notes.kt", layer},
		{"ui", pkg + "ui/Theme.kt", "core/ui/src/main/kotlin/com/x/Theme.kt", ui},
		{"feature", pkg + "ui/notes/NotesViewModel.kt", "feature/notes/src/main/kotlin/com/x/NotesViewModel.kt", ui},
		{"androidMain", "shared/src/androidMain/kotlin/com/x/data/Repo.kt", "shared/data/src/androidMain/kotlin/com/x/Repo.kt", layer},
		{"ui module androidMain", "shared/src/androidMain/kotlin/com/x/ui/Theme.kt", "shared/ui/src/androidMain/kotlin/com/x/Theme.kt", ui},
		{"feature module commonMain", "shared/src/commonMain/kotlin/com/x/ui/Notes.kt", "feature/notes/src/commonMain/kotlin/com/x/Notes.kt", ui},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, path := range []string{c.inPkg, c.module} {
				if diff := cmp.Diff(c.want, loaded(path)); diff != "" {
					t.Errorf("loaded(%q) mismatch (-want +got):\n%s", path, diff)
				}
			}
		})
	}
	for _, c := range []struct {
		path string
		want []string
	}{
		{"core/data/build.gradle.kts", []string{"core-supply.md"}},
		{"core/data/src/main/res/values/strings.xml", nil},
		{"core/data/src/main/AndroidManifest.xml", nil},
		{"core/ui/src/main/res/values/strings.xml", nil},
		{"feature/notes/src/main/res/values/strings.xml", nil},
	} {
		t.Run(c.path, func(t *testing.T) {
			if diff := cmp.Diff(c.want, loaded(c.path)); diff != "" {
				t.Errorf("loaded(%q) mismatch (-want +got):\n%s", c.path, diff)
			}
		})
	}
}
