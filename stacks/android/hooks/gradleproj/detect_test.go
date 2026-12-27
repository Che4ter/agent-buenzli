package gradleproj

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const (
	settings  = "include(\":app\")\n"
	catalogue = "[plugins]\nandroid-application = { id = \"com.android.application\", version.ref = \"agp\" }\n"
	appBuild  = "plugins {\n    id(\"com.android.application\") version \"9.5.3\"\n}\n"
	jvmBuild  = "plugins {\n    kotlin(\"jvm\") version \"2.5.0\"\n}\n"
)

func TestProjectRoot(t *testing.T) {
	cases := []struct {
		name       string
		files      map[string]string
		start, top string
		want       string // "-": no Android project
	}{
		{"version catalogue", map[string]string{"settings.gradle.kts": settings, "gradle/libs.versions.toml": catalogue, "app/src/main/A.kt": ""}, "app/src/main", ".", "."},
		{"a catalogue of another name", map[string]string{"settings.gradle.kts": settings, "gradle/android.versions.toml": catalogue}, ".", ".", "."},
		{"plugin in the root build file", map[string]string{"settings.gradle": settings, "build.gradle": "plugins { id 'com.android.library' version '9.5.3' apply false }\n"}, ".", ".", "."},
		{"the old classpath form", map[string]string{"settings.gradle": settings, "build.gradle": "buildscript { dependencies { classpath 'com.android.tools.build:gradle:8.1.0' } }\n"}, ".", ".", "."},
		{"plugin in the settings file", map[string]string{"settings.gradle.kts": "pluginManagement { plugins { id(\"com.android.application\") version \"9.5.3\" } }\n"}, ".", ".", "."},
		{"plugin in the module only", map[string]string{"settings.gradle.kts": settings, "app/build.gradle.kts": appBuild}, ".", ".", "."},
		{"a multiplatform library", map[string]string{"settings.gradle.kts": settings, "shared/build.gradle.kts": "plugins { id(\"com.android.kotlin.multiplatform.library\") }\n"}, ".", ".", "."},
		{"an included build is not the project", map[string]string{"settings.gradle.kts": settings, "gradle/libs.versions.toml": catalogue, "build-logic/settings.gradle.kts": "", "build-logic/build.gradle.kts": jvmBuild}, "build-logic", ".", "."},
		{"a Kotlin server", map[string]string{"settings.gradle.kts": settings, "build.gradle.kts": jvmBuild, "gradle/libs.versions.toml": "[versions]\nktor = \"3.1\"\n"}, ".", ".", "-"},
		{"named in a comment only", map[string]string{"settings.gradle.kts": settings, "build.gradle.kts": "// not com.android.application\n", "gradle/libs.versions.toml": "# com.android.library\n"}, ".", ".", "-"},
		{"another plugin of that name start", map[string]string{"settings.gradle.kts": settings, "build.gradle.kts": "plugins { id(\"com.android.applications\") }\n"}, ".", ".", "-"},
		{"an included build that compiles against the plugin", map[string]string{"settings.gradle.kts": settings, "app/build.gradle.kts": appBuild, "build-logic/settings.gradle.kts": "", "build-logic/build.gradle.kts": "dependencies { compileOnly(\"com.android.tools.build:gradle:9.5.3\") }\n"}, "build-logic", ".", "."},
		{"a catalogue with group and name", map[string]string{"settings.gradle.kts": settings, "gradle/libs.versions.toml": "agp = { group = \"com.android.tools.build\", name = \"gradle\", version = \"9.5.3\" }\n"}, ".", ".", "."},
		{"a plugin in one string", map[string]string{"settings.gradle.kts": settings, "gradle/libs.versions.toml": "android-application = \"com.android.application:9.5.3\"\n"}, ".", ".", "."},
		{"the library in one string", map[string]string{"settings.gradle.kts": settings, "gradle/libs.versions.toml": "agp = \"com.android.tools.build:gradle:9.5.3\"\n"}, ".", ".", "."},
		{"another library of the plugin's group", map[string]string{"settings.gradle.kts": settings, "gradle/libs.versions.toml": "agp = { group = \"com.android.tools.build\", name = \"gradle-api\", version = \"9.5.3\" }\n"}, ".", ".", "-"},
		{"behind an address on the same line", map[string]string{"settings.gradle.kts": "pluginManagement { repositories { maven(\"https://example.invalid/m\") }; plugins { id(\"com.android.application\") } }\n"}, ".", ".", "."},
		{"a backup of a build file", map[string]string{"settings.gradle.kts": settings, "build.gradle.bak": appBuild}, ".", ".", "-"},
		{"no settings file", map[string]string{"app/build.gradle.kts": appBuild}, ".", ".", "-"},
		{"below the start only, as in a Flutter app", map[string]string{"android/settings.gradle": settings, "android/app/build.gradle": appBuild}, ".", ".", "-"},
		{"not above the Git root", map[string]string{"settings.gradle.kts": settings, "gradle/libs.versions.toml": catalogue, "repo/x": ""}, "repo", "repo", "-"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "a [b")
			for name, text := range c.files {
				path := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(root, c.start), 0o755); err != nil {
				t.Fatal(err)
			}
			want := ""
			if c.want != "-" {
				want = filepath.Join(root, c.want)
			}
			got, err := ProjectRoot(t.Context(), filepath.Join(root, c.start), filepath.Join(root, c.top))
			if got != want || err != nil {
				t.Errorf("ProjectRoot(%q, %q) = %q, %v, want %q, nil", c.start, c.top, got, err, want)
			}
		})
	}
}

func TestProjectRootCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := ProjectRoot(ctx, t.TempDir(), ""); got != "" || !errors.Is(err, context.Canceled) {
		t.Errorf("ProjectRoot with a cancelled ctx = %q, %v, want \"\", context.Canceled", got, err)
	}
}

func TestProjectRootUnreadable(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "settings.gradle.kts"), make([]byte, maxFile+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := ProjectRoot(t.Context(), root, root); got != "" || err == nil {
		t.Errorf("ProjectRoot with a settings file over the limit = %q, %v, want \"\" and an error", got, err)
	}
}
