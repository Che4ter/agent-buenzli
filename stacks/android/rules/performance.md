---
paths:
  - "**/app/build.gradle.kts"
  - "**/baselineprofile/**"
  - "**/benchmark/**"
  - "**/*Application.kt"
---
<!-- stacks/android/rules/performance.md · loads on the app build script, benchmark and baseline-profile modules and the Application -->

# Performance

Skills: `jetpack-compose-performance` (recomposition), `android-profiler` (traces), `anr-audit-and-fix` (`android-agent.md`). Compose compiler reports: AND-10 in `android-compose.md`.

- **GRADLE-17** Release builds run the Android code shrinker in full mode: on AGP 9.3 and later `optimization { enable = true }` with keep rules in `src/<variant>/keepRules/*.keep`; before 9.3, `isMinifyEnabled = true` and `isShrinkResources = true` with `proguard-android-optimize.txt`. *(planned check: ReleaseMinifyEnabled)*
- **GRADLE-18** Generate baseline and startup profiles with the Baseline Profile Gradle plugin from Macrobenchmark critical user journeys.
- **KTTEST-13** A Macrobenchmark guards startup and one main scroll against regressions. *(planned check: StartupBenchmarkBudget)*
- **AND-09** No disk or network I/O on the main thread; StrictMode is on in debug builds.
- **AND-11** Startup shows content or a progress cue within 2 seconds. *(planned check: StartupTtidBudget)*
- **AND-17** `Application.onCreate` does no I/O and builds no expensive object eagerly; heavy initializers are lazy, or run through `androidx.startup` with their `dependencies()` stated.
