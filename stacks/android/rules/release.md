---
paths:
  - "**/app/build.gradle.kts"
  - "**/gradle.properties"
  - "**/proguard-rules.pro"
  - "**/keepRules/*.keep"
---
<!-- stacks/android/rules/release.md · loads on the app build script, gradle.properties and keep rules -->

# Release

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Skill: `r8-analyzer`. Build hygiene: `android-gradle.md`. Full-mode code shrinking: GRADLE-17 in `android-performance.md`.

- **GRADLE-11** Keep rules are narrow (members of specific classes); no package-wide `-keep class x.** { *; }`, no `-dontoptimize`, no `-dontobfuscate`. *(check: structure test NarrowKeepRules)*
- **GRADLE-12** Prefer codegen libraries over reflection, so keep rules stay unnecessary.
- **GRADLE-13** Native libraries are 16 KB page-aligned; verify the release APK with `zipalign -c -P 16 -v 4`. *(check: lint Aligned16KB, native libraries of dependencies)*
- **GRADLE-14** `(policy)` `versionCode` is monotonic and derived in one place; `versionName` is semver.
- **GRADLE-15** Analyse the release build (`android` CLI `analyze`, the shrinker's configuration analyzer) before the first public release.
- **GRADLE-16** `(policy)` Builds are reproducible: no timestamps or machine paths in `BuildConfig`; verify the Gradle wrapper checksum.
