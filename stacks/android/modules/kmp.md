---
paths:
  - "**/src/commonMain/**"
  - "**/src/*Main/**"
  - "**/src/commonTest/**"
  - "**/{model,domain}/src/main/**/*.kt"
  - "**/build.gradle.kts"
---
<!-- stacks/android/modules/kmp.md · shared source sets, common tests and build files (opt-in) -->

# Kotlin Multiplatform readiness

**Use when:** some modules are Kotlin Multiplatform, or pure-Kotlin modules are meant to become KMP later. Skip it for an Android-only app that will stay Android-only. Of those pure modules, `model` and `domain` load this file; add others through `[overrides."android-kmp.md"]` in `buenzli.toml`, whose `paths` replace the list.

Pure modules: ANDARCH-10. Containers in shared code: ANDARCH-15.

- **KT-13** `commonMain` and KMP-ready modules use no `android.*`, no `java.*` beyond an allow-list, and no Android-only androidx artifact. *(check: Kotlin compiler, in a module with a non-JVM target)*
- **KT-14** `expect`/`actual` only for small platform primitives (such as the database file's path); anything bigger is an interface in common code with a platform implementation passed in through a constructor. *(planned check: ExpectActualAllowList)*
- **GRADLE-19** A KMP-ready module depends only on libraries that publish KMP artifacts (for example Room 3, kotlinx-coroutines, kotlinx-serialization, kotlinx-datetime). *(planned check: KmpDependencyAllowList)*
- **KTTEST-17** Tests of shared logic live in `commonTest` and use `kotlin.test`, not JUnit-specific APIs. *(planned check: CommonTestNoJUnit)*
