---
paths:
  - "**/*.gradle.kts"
  - "**/gradle/*.versions.toml"
  - "**/gradle.properties"
---
<!-- stacks/android/rules/gradle.md · loads on Gradle build scripts, the version catalog and gradle.properties · also holds KT-06 (KDoc where explicit API mode is on) and the project-level test set KTTEST-01, KTTEST-02 -->

# Build hygiene

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Release and code shrinking: `android-release.md`.

- **GRADLE-01** Every version lives in `gradle/libs.versions.toml`; no inline versions. *(check: lint UseTomlInstead)*
- **GRADLE-02** No unused or misdeclared dependencies (`api` versus `implementation`). *(check: Dependency Analysis Gradle Plugin `buildHealth`)*
- **GRADLE-03** No debug-only libraries in release: tooling goes in `debugImplementation`. *(check: Dependency Analysis Gradle Plugin `buildHealth`)*
- **GRADLE-04** Keep `targetSdk` and `compileSdk` at the latest available; guard newer APIs with version checks. `OldTargetApi` reports once Lint knows a newer platform: set it to `informational`, so that GRADLE-05 does not turn a new release into a build break, and raise the target as a planned change (policy). *(check: lint NewApi, ObsoleteSdkInt, OldTargetApi)*
- **GRADLE-05** Lint runs with `warningsAsErrors`, `abortOnError` and `checkDependencies = true` in the app module; a Kotlin or Java module without Android applies the plugin `com.android.lint`, else Lint leaves it out and says so only in the build log. A baseline carries its reason in the build conventions, and baselines only shrink.
- **GRADLE-06** `(policy)` Dependency updates come from a scheduled versions report, never from a mid-task bump and never as a build break.
- **GRADLE-07** Use no non-SDK interfaces. *(check: lint DiscouragedPrivateApi, PrivateApi)*
- **GRADLE-08** Declare repositories once in `settings.gradle.kts` with content filters and `RepositoriesMode.FAIL_ON_PROJECT_REPOS`.
- **GRADLE-09** Library and core modules turn on explicit API mode (`kotlin { explicitApi() }`), so every public declaration states its visibility and return type. *(check: Kotlin compiler explicitApi)*
- **KT-06** Every public declaration of a library or core module has KDoc whose first sentence is a summary fragment. *(check: detekt UndocumentedPublicClass, UndocumentedPublicFunction (opt-in))*
- **GRADLE-10** Compiler warnings are errors in every module (`allWarningsAsErrors = true`). *(check: Kotlin compiler allWarningsAsErrors)*

## Test set (project level)

- **KTTEST-01** Minimum test set: ViewModels (including their flows), repositories and data sources, a navigation regression test, and a Macrobenchmark for startup.
- **KTTEST-02** `(policy)` Enforce a coverage floor per module (Kover or JaCoCo). *(check: Kover koverVerify)*
