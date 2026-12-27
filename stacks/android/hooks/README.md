# Android hooks

There are none yet. The folder holds the detector `android.project_root` (`gradleproj/`), which tells the plugin that a project is an Android project, so the setup check offers `android` for `stacks` in `buenzli.toml` (`core.stacks`).

A folder is the root of an Android project when it holds `settings.gradle.kts` or `settings.gradle` and one of these files names the Android Gradle plugin outside a `//` or `#` comment: the settings or build file there, a version catalogue `gradle/*.versions.toml`, or the build file of a folder right below. A build file that only compiles against the plugin's library (`compileOnly("com.android.tools.build:gradle:…")`) builds a Gradle plugin and does not count; a version catalogue that lists that library does, also in a project that only builds such a plugin. Decline the offer there. The nearest such folder at or above the session folder counts, up to the Git root. An included build without the plugin (`build-logic`) leads to the project around it.

Not found: a project whose Android build lies below the session folder only (`android/` of a Flutter or React Native app), and one that names the plugin only two folders or more below the root or in a precompiled script plugin. Add `android` to `stacks` by hand there; the rules do not need the detector.
