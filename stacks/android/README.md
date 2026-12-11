# stacks/android (Android, Kotlin)

Rules for agent-built Android apps: Kotlin, Jetpack Compose, Material 3 Expressive, Navigation 3, Room and KMP-ready module layouts. Status: **early** (0.1.0, 2026-12-01): research-based, from a young project, not yet battle-tested. There is no plugin and no `checks/` package yet; the checks the rules name are tool checks (Android Lint, detekt, ktlint with compose-rules, modules-graph-assert, Dependency Analysis Gradle Plugin, Roborazzi ATF) or planned ones.


| Folder | What |
|---|---|
| `rules/` | path-scoped rule files (`paths:` frontmatter), `digest.md` always loaded; copy procedure in [rules/README.md](rules/README.md) |
| `modules/` | opt-in rule files with a **Use when** paragraph (manual DI, Navigation 3, Room, KMP, background work, Roborazzi screenshots): [modules/README.md](modules/README.md) |
| `CHANGELOG.md` | every new or tightened rule or check with its expected effect |

- **Rule ids** come from the Android prefixes in `core/id-prefixes.txt`: `KT-` (Kotlin language, failure paths, KMP source rules), `KTCORO-` (coroutines and Flow), `KTTEST-` (tests, screenshots, benchmarks), `ANDUI-` (UI layer, Compose, adaptive, theming, motion, system UI, Navigation 3), `ANDA11Y-` (accessibility), `ANDDATA-` (data, contract, offline and sync, Room), `ANDARCH-` (architecture, modules, DI), `AND-` (the rest of the Android framework: localization, notifications and runtime permissions, performance, background work, agent tools), `ANDSEC-` (security, privacy, permissions), `GRADLE-` (build, release, code shrinking, baseline profiles). `android-design.md` holds the spec-time decision rules, each under the prefix of the area it decides (mostly `ANDARCH-`). Ids have two or three digits (`KTTEST-01`, `ANDA11Y-01`), gap-free per prefix, and are permanent. File shape and rule-line grammar: [core/templates/rule-file-template.md](../../core/templates/rule-file-template.md).
- **Rule budget:** rules whose `paths:` match every Kotlin file total at most about 40 lines, digest included. Today: `digest.md` 19 and `kotlin.md` 12 non-blank lines below the frontmatter, 31 in all (2026-12-11). Per-edit cost is measured too: a Compose screen edit loads at most ~25 KB of `android-*.md` files (all modules taken: about 20 KB, 9 files), a ViewModel test or a plain Kotlin file under 10 KB. Everything else is scoped by path conventions, or left out where a linter already enforces it.
- **Markers:** the native suppression of the check's own id plus a `reason:` comment, see "Exemptions and markers" (KT-11). Planned checks too: `@Suppress("NoDestructiveMigrationInMain") // reason: <why>` (ANDDATA-19).

## Layer globs

The globs match by path convention and need no placeholder; adjust them to the project's real layout when copying (for example `**/app/build.gradle.kts` to the app module's path). Each file lists its globs one per line. `MAIN` below stands for `**/src/{main,*Main}/**` (production sources of an Android or KMP module); `data`, `ui` and `designsystem` match as a package folder under it and as a module folder above `src/main` (`MAIN/data/**` stands for both forms), so their tests (`src/test`, `src/androidTest`, `src/commonTest`) and the build scripts beside them load the test rules, not the layer rules. "UI globs" are `MAIN/ui/**/*.kt`, `**/*Screen.kt`, `**/*Route.kt`, `**/*Component*.kt`; a feature module's own folder is not a UI glob, because it also holds build scripts, tests and data code. Name globs end in the role (`**/*ViewModel.kt`, `**/*Repository.kt`), so a `…ViewModelTest.kt` loads the test rules, not the ViewModel rules again. A glob that pulls in a file whose rules cannot apply to the edited file is a defect.

| Output file | Prefixes | `paths:` |
|---|---|---|
| `android-digest.md` | cites all | none (always loaded; counts against the 40-line budget) |
| `android-kotlin.md` | `KT-` | `**/*.kt`, `**/*.kts` (counts against the 40-line budget) |
| `android-coroutines.md` | `KTCORO-` | `**/*Repository.kt`, `**/*ViewModel.kt`, `**/*UseCase.kt`, `**/*Container.kt`, `MAIN/data/**/*.kt`, `**/{domain,sync,work,di}/**/*.kt` |
| `android-testing.md` | `KTTEST-` | `**/src/test/**`, `**/src/androidTest/**`, `**/src/*Test/**` |
| `android-architecture.md` | `ANDARCH-` | `**/settings.gradle.kts`, `**/build.gradle.kts`, `**/{model,domain}/**`, `MAIN/data/**`, `**/*Repository.kt`, `**/*UseCase.kt`, `**/*ViewModel.kt`, `**/*Activity.kt` |
| `android-ui-layer.md` | `ANDUI-` | `**/*ViewModel.kt`, `**/*UiState*.kt`, `**/*Screen.kt`, `**/*Route.kt` |
| `android-compose.md`, `android-accessibility.md` | `ANDUI-`, `ANDA11Y-`, `AND-` | UI globs, `MAIN/designsystem/**/*.kt` |
| `android-adaptive.md` | `ANDUI-` | `**/*Screen.kt`, `**/navigation/**`, `**/*Activity.kt`, `**/AndroidManifest.xml` |
| `android-theming.md` | `ANDUI-` | UI globs, `MAIN/designsystem/**/*.kt`, `**/theme/**`, `**/res/values*/**` |
| `android-motion.md` | `ANDUI-`, `ANDA11Y-` | `MAIN/designsystem/**/*.kt`, `**/{theme,navigation}/**`, `**/*Animation*.kt`, `**/*Transition*.kt` |
| `android-system-ui.md` | `ANDUI-` | `**/*Activity.kt`, `**/AndroidManifest.xml`, `**/navigation/**`, `**/*Screen.kt`, `**/*Sheet*.kt`, `**/*Dialog*.kt` |
| `android-localization.md` | `AND-` | UI globs, `**/res/values*/**`, `**/res/resources.properties`, `**/app/build.gradle.kts` |
| `android-permissions.md` | `ANDSEC-`, `AND-` | `**/AndroidManifest.xml`, `**/notification/**`, `**/*Permission*.kt`, `**/*Notification*.kt` |
| `android-data.md` | `ANDDATA-`, `KT-` | `MAIN/data/**`, `**/{database,network,domain,sync}/**`, `**/*Repository.kt` |
| `android-serialization.md` | `ANDDATA-` | `**/{contract,network,remote}/**`, `**/*Dto.kt`, `**/*Serializer*.kt` |
| `android-security.md` | `ANDSEC-` | `**/AndroidManifest.xml`, `**/res/xml/**`, `MAIN/data/**`, `**/{network,auth,notification}/**`, `**/*WebView*.kt`, `**/*Activity.kt`, `**/*Service.kt`, `**/*Receiver.kt`, `**/app/build.gradle.kts`, `**/gradle.properties` |
| `android-privacy.md` | `ANDSEC-` | `MAIN/data/**`, `**/{network,log,logging}/**`, `**/*Logger*.kt`, `**/*Application.kt`, `**/AndroidManifest.xml`, `**/proguard-rules.pro`, `**/keepRules/*.keep` |
| `android-gradle.md` | `GRADLE-`, `KT-`, `KTTEST-` | `**/*.gradle.kts`, `**/gradle/*.versions.toml`, `**/gradle.properties` |
| `android-release.md` | `GRADLE-` | `**/app/build.gradle.kts`, `**/gradle.properties`, `**/proguard-rules.pro`, `**/keepRules/*.keep` |
| `android-performance.md` | `GRADLE-`, `KTTEST-`, `AND-` | `**/app/build.gradle.kts`, `**/baselineprofile/**`, `**/benchmark/**`, `**/*Application.kt` |
| `android-agent.md` | `AND-` | `**/AndroidManifest.xml`, `**/settings.gradle.kts`, `**/gradle/*.versions.toml`; otherwise read on demand (the digest points to its skill table) |
| `android-design.md` | `ANDARCH-23`–`ANDARCH-37`, `ANDSEC-22`, `ANDA11Y-10`, `ANDUI-71`, `AND-18`, `KTTEST-27`, `KTTEST-28` | `docs/**/specs/*.md`, `docs/**/plans/*.md` (loads on specs and plans, never on code) |

Modules and their globs: [modules/README.md](modules/README.md). Output names carry the stack prefix (`android-*.md`; root `CLAUDE.md`, "Rule output names"). The digest (`rules/digest.md`, copied as `android-digest.md`) follows the Elixir pattern: one numbered line per rule that matters most, each citing its rule ids.

## Choosing dependency injection

The stack has no DI default: each project picks one and records the decision with its reason in its own docs, and revisits it when the graph or the libraries change. Constructor injection holds in every case (ANDARCH-13).

| Option | Fits when | Mind |
|---|---|---|
| Manual DI (module `di-manual.md`) | small graph, KMP-ready shared modules, no code generation wanted | containers grow by hand; ANDARCH-18 sets the split point |
| Metro (https://zacsweers.github.io/metro/) | compile-time graph that works in KMP; feature modules contribute bindings, multibindings, several scopes | check its current support for the targets and Android integrations the project needs |
| Hilt (https://developer.android.com/training/dependency-injection/hilt-android) | Android-only app; the official recommendation once an app has several screens with ViewModels, uses WorkManager or scopes ViewModels to the back stack (https://developer.android.com/topic/architecture/recommendations) | Android-only: shared KMP modules stay DI-free (ANDARCH-15) |
| Koin (https://insert-koin.io/) | runtime resolution, KMP support, no code generation | graph errors surface at run time, so a test resolves the whole graph |

## Sources per file

The official pages each rule file rests on; for `rules/design.md` the section per rule is in "Sources per rule" below. They stay out of the rule files, so a copied file spends its lines on rules.

| File | Sources |
|---|---|
| `rules/accessibility.md` | https://developer.android.com/develop/ui/compose/accessibility/api-defaults, https://developer.android.com/develop/ui/compose/accessibility/testing, https://developer.android.com/design/ui/mobile/guides/foundations/accessibility, https://developer.android.com/docs/quality-guidelines/core-app-quality, https://github.com/takahirom/roborazzi |
| `rules/adaptive.md` | https://developer.android.com/docs/quality-guidelines/adaptive-app-quality/tier-3, https://developer.android.com/docs/quality-guidelines/core-app-quality, https://developer.android.com/develop/ui/compose/layouts/adaptive, https://developer.android.com/training/testing/fundamentals/strategies |
| `rules/agent.md` | https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/studio/write/lint |
| `rules/architecture.md` | https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/topic/architecture/domain-layer, https://developer.android.com/topic/architecture/data-layer, https://developer.android.com/topic/modularization/patterns, https://developer.android.com/kotlin/style-guide, https://github.com/android/nowinandroid/blob/main/docs/ArchitectureLearningJourney.md, https://github.com/jraska/modules-graph-assert |
| `rules/compose.md` | https://developer.android.com/develop/ui/compose/state-hoisting, https://android.googlesource.com/platform/frameworks/support/+/androidx-main/compose/docs/compose-component-api-guidelines.md, https://android.googlesource.com/platform/frameworks/support/+/androidx-main/compose/docs/compose-api-guidelines.md, https://developer.android.com/develop/ui/compose/performance/bestpractices, https://developer.android.com/develop/ui/compose/performance/stability/fix, https://developer.android.com/develop/ui/compose/tooling/lint, https://developer.android.com/jetpack/androidx/releases/compose-runtime, https://developer.android.com/develop/ui/compose/system/material-insets, https://developer.android.com/kotlin/style-guide, https://mrmans0n.github.io/compose-rules/ (ktlint rule ids) |
| `rules/coroutines.md` | https://developer.android.com/kotlin/coroutines/coroutines-best-practices, https://developer.android.com/kotlin/flow/test, https://developer.android.com/topic/architecture/data-layer, https://developer.android.com/kotlin/style-guide, https://detekt.dev/docs/rules/coroutines |
| `rules/data.md` | https://developer.android.com/topic/architecture/data-layer, https://developer.android.com/topic/architecture/data-layer/offline-first, https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/topic/architecture/ui-layer/state-production, https://developer.android.com/develop/background-work/background-tasks/persistent/getting-started/define-work, https://kotlinlang.org/docs/exceptions.html, https://kotlinlang.org/api/core/kotlin-stdlib/kotlin.time/-clock/ |
| `rules/gradle.md` | https://docs.gradle.org/current/userguide/platforms.html, https://docs.gradle.org/current/userguide/declaring_repositories.html, https://developer.android.com/studio/write/lint, https://developer.android.com/topic/modularization/patterns, https://developer.android.com/docs/quality-guidelines/core-app-quality, https://kotlinlang.org/docs/api-guidelines-simplicity.html, https://github.com/autonomousapps/dependency-analysis-gradle-plugin |
| `rules/kotlin.md` | https://developer.android.com/kotlin/style-guide, https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/develop/ui/compose/performance/stability/fix, https://kotlinlang.org/docs/api-guidelines-simplicity.html, https://kotlinlang.org/docs/api-guidelines-predictability.html, https://kotlinlang.org/docs/inline-classes.html, https://kotlinlang.org/docs/exceptions.html, https://developer.android.com/kotlin/coroutines/coroutines-best-practices |
| `rules/localization.md` | https://developer.android.com/guide/topics/resources/localization, https://developer.android.com/guide/topics/resources/pseudolocales, https://developer.android.com/guide/topics/resources/app-languages, https://developer.android.com/develop/ui/compose/resources |
| `rules/motion.md` | https://developer.android.com/reference/kotlin/androidx/compose/material3/MotionScheme, https://developer.android.com/reference/kotlin/androidx/compose/material3/MaterialExpressiveTheme.composable, https://developer.android.com/develop/ui/compose/animation/choose-api, https://developer.android.com/develop/ui/compose/animation/quick-guide, https://developer.android.com/develop/ui/compose/animation/testing, https://developer.android.com/develop/ui/compose/animation/shared-elements, https://developer.android.com/develop/ui/compose/animation/shared-elements/navigation, https://developer.android.com/guide/navigation/navigation-3/animate-destinations, https://developer.android.com/develop/ui/compose/system/predictive-back-setup, https://developer.android.com/develop/ui/compose/components/pull-to-refresh, https://developer.android.com/reference/kotlin/androidx/compose/ui/MotionDurationScale, https://developer.android.com/jetpack/androidx/releases/compose-material3 |
| `rules/performance.md` | https://developer.android.com/topic/performance/app-optimization/enable-app-optimization, https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/topic/performance/baselineprofiles/overview, https://developer.android.com/docs/quality-guidelines/core-app-quality, https://developer.android.com/develop/ui/compose/performance/stability/diagnose, https://developer.android.com/topic/libraries/app-startup |
| `rules/permissions.md` | https://developer.android.com/training/permissions/requesting, https://developer.android.com/guide/topics/permissions/overview, https://developer.android.com/develop/ui/compose/notifications/notification-permission |
| `rules/privacy.md` | https://developer.android.com/privacy-and-security/security-tips, https://developer.android.com/guide/topics/permissions/overview |
| `rules/release.md` | https://developer.android.com/topic/performance/app-optimization/library-optimization, https://developer.android.com/blog/posts/configure-and-troubleshoot-r8-keep-rules, https://developer.android.com/guide/practices/page-sizes, https://developer.android.com/studio/publish/versioning, https://docs.gradle.org/current/userguide/gradle_wrapper.html |
| `rules/security.md` | https://developer.android.com/privacy-and-security/security-best-practices, https://developer.android.com/privacy-and-security/security-tips, https://developer.android.com/privacy-and-security/security-config, https://developer.android.com/privacy-and-security/risks/backup-best-practices, https://developer.android.com/privacy-and-security/risks/cross-app-scripting, https://developer.android.com/privacy-and-security/risks/sensitive-data-external-storage, https://developer.android.com/jetpack/androidx/releases/security, https://developer.android.com/privacy-and-security/keystore |
| `rules/serialization.md` | https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/topic/architecture/data-layer, https://developer.android.com/topic/modularization/patterns, https://developer.android.com/topic/performance/app-optimization/library-optimization, https://kotlinlang.org/docs/serialization.html, https://github.com/Kotlin/kotlinx.serialization/blob/master/docs/json.md |
| `rules/system-ui.md` | https://developer.android.com/develop/ui/compose/system/setup-e2e, https://developer.android.com/develop/ui/compose/system/material-insets, https://developer.android.com/develop/ui/compose/system/predictive-back-setup, https://developer.android.com/guide/navigation/custom-back/predictive-back-gesture, https://developer.android.com/guide/navigation/navigation-event/handle-back |
| `rules/testing.md` | https://developer.android.com/kotlin/flow/test, https://developer.android.com/training/testing/fundamentals/test-doubles, https://developer.android.com/training/testing/fundamentals/strategies, https://developer.android.com/kotlin/coroutines/coroutines-best-practices, https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/kotlin/style-guide, https://kotlinlang.org/docs/coding-conventions.html |
| `rules/theming.md` | https://developer.android.com/develop/ui/compose/designsystems/material3, https://developer.android.com/docs/quality-guidelines/core-app-quality, https://developer.android.com/design/ui/mobile/guides/foundations/accessibility, https://m3.material.io/foundations/design-tokens/overview |
| `rules/ui-layer.md` | https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/topic/architecture/ui-layer, https://developer.android.com/topic/architecture/ui-layer/events, https://developer.android.com/topic/architecture/ui-layer/state-production, https://developer.android.com/topic/libraries/architecture/viewmodel, https://developer.android.com/develop/ui/compose/state-hoisting, https://developer.android.com/develop/ui/compose/resources, https://developer.android.com/guide/topics/resources/localization, https://developer.android.com/privacy-and-security/security-tips, https://developer.android.com/kotlin/coroutines/coroutines-best-practices, https://mrmans0n.github.io/compose-rules/rules/ |
| `rules/design.md` | https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/topic/modularization/patterns, https://github.com/android/nowinandroid/blob/main/docs/ModularizationLearningJourney.md, https://developer.android.com/topic/architecture/ui-layer, https://developer.android.com/topic/libraries/architecture/saving-states, https://developer.android.com/topic/architecture/data-layer/offline-first, https://developer.android.com/guide/navigation/navigation-3/basics, https://developer.android.com/guide/navigation/navigation-3/save-state, https://developer.android.com/develop/background-work/background-tasks, https://developer.android.com/develop/background-work/background-tasks/persistent, https://developer.android.com/training/dependency-injection, https://developer.android.com/training/permissions/requesting, https://developer.android.com/guide/topics/ui/accessibility/testing, https://developer.android.com/docs/quality-guidelines/adaptive-app-quality, https://developer.android.com/guide/topics/resources/localization, https://developer.android.com/guide/topics/resources/app-languages, https://developer.android.com/training/testing/fundamentals/strategies |
| `modules/background-work.md` | https://developer.android.com/develop/background-work/background-tasks/data-transfer-options, https://developer.android.com/develop/background-work/background-tasks/persistent/how-to/long-running, https://developer.android.com/topic/architecture/data-layer/offline-first, https://developer.android.com/develop/background-work/background-tasks/testing/persistent/worker-impl |
| `modules/di-manual.md` | https://developer.android.com/training/dependency-injection, https://developer.android.com/training/dependency-injection/manual, https://developer.android.com/topic/architecture/recommendations, https://developer.android.com/guide/navigation/navigation-3/recipes/passingarguments, https://developer.android.com/topic/libraries/architecture/viewmodel/viewmodel-factories, https://developer.android.com/develop/background-work/background-tasks/persistent/configuration/custom-configuration, https://zacsweers.github.io/metro/ |
| `modules/kmp.md` | https://kotlinlang.org/docs/multiplatform/multiplatform-expect-actual.html, https://kotlinlang.org/docs/multiplatform/multiplatform-run-tests.html, https://developer.android.com/kotlin/multiplatform, https://developer.android.com/topic/modularization/patterns |
| `modules/navigation3.md` | https://developer.android.com/guide/navigation/navigation-3/basics, https://developer.android.com/guide/navigation/navigation-3/save-state, https://developer.android.com/guide/navigation/navigation-3/animate-destinations, https://developer.android.com/guide/navigation/navigation-3/recipes/common-ui, https://developer.android.com/guide/navigation/navigation-3/recipes/multiple-backstacks, https://developer.android.com/jetpack/androidx/releases/navigation3, https://developer.android.com/topic/architecture/ui-layer/events, https://developer.android.com/guide/navigation/navigation-3/return-results |
| `modules/room.md` | https://developer.android.com/jetpack/androidx/releases/room3, https://developer.android.com/training/data-storage/room/migrating-db-versions, https://developer.android.com/kotlin/multiplatform/room, https://developer.android.com/kotlin/multiplatform/sqlite, https://developer.android.com/training/testing/fundamentals/test-doubles, https://developer.android.com/topic/architecture/data-layer/offline-first |
| `modules/screenshots-roborazzi.md` | https://github.com/takahirom/roborazzi, https://developer.android.com/develop/ui/compose/animation/testing, https://developer.android.com/develop/ui/compose/accessibility/testing, https://developer.android.com/docs/quality-guidelines/adaptive-app-quality/tier-3 |

## Sources per rule

For `rules/design.md`, each rule id with its source and section, read 2026-12-11. `(policy)` rules name the closest source; they rest on a decision. Key:

| Short | Source |
|---|---|
| REC | Recommendations for Android architecture, https://developer.android.com/topic/architecture/recommendations |
| MOD | Common modularization patterns, https://developer.android.com/topic/modularization/patterns |
| NIA | Now in Android, Modularization learning journey, https://github.com/android/nowinandroid/blob/main/docs/ModularizationLearningJourney.md |
| UI | UI layer, https://developer.android.com/topic/architecture/ui-layer |
| SAVE | Save UI states, https://developer.android.com/topic/libraries/architecture/saving-states |
| OFF | Build an offline-first app, https://developer.android.com/topic/architecture/data-layer/offline-first |
| NAV3 | Navigation 3 basics, https://developer.android.com/guide/navigation/navigation-3/basics |
| NAV3-SAVE | Navigation 3, save and manage navigation state, https://developer.android.com/guide/navigation/navigation-3/save-state |
| BG | Background tasks overview, https://developer.android.com/develop/background-work/background-tasks |
| WM | Persistent work (WorkManager), https://developer.android.com/develop/background-work/background-tasks/persistent |
| DI | Dependency injection in Android, https://developer.android.com/training/dependency-injection |
| PERM | Request runtime permissions, https://developer.android.com/training/permissions/requesting |
| A11Y-TEST | Test your app's accessibility, https://developer.android.com/guide/topics/ui/accessibility/testing |
| ADAPT | Adaptive app quality guidelines, https://developer.android.com/docs/quality-guidelines/adaptive-app-quality |
| L10N | Localize your app, https://developer.android.com/guide/topics/resources/localization |
| LANG | Per-app language preferences, https://developer.android.com/guide/topics/resources/app-languages |
| TEST | Testing strategies, https://developer.android.com/training/testing/fundamentals/strategies |

- `rules/design.md`: ANDARCH-23 MOD "Types of modules", "Module to module communication"; NIA "Feature modules" (the `api` / `impl` split); the code rule ANDARCH-09 · ANDARCH-24 MOD "Prefer Kotlin & Java modules" · ANDARCH-25 REC "Layered architecture", "Models" · ANDARCH-26 UI "Define UI state", "Additional considerations"; REC "Expose a UI state" · ANDARCH-27 UI "Manage state with Unidirectional Data Flow"; REC "Do not send events from the ViewModel to the UI" · ANDARCH-28 SAVE "Options for preserving UI state", "Managing UI state: divide and conquer" · ANDARCH-29 OFF "The local data source", "Model data in an offline-first app" · ANDARCH-30 OFF "Write strategies" · ANDARCH-31 OFF "Synchronization and conflict resolution", "Conflict resolution" · ANDARCH-32 REC "Use a single-activity application"; NAV3 "Create a back stack"; MOD "Module to module communication" (the app module as mediator); NIA "Feature modules" · ANDARCH-33 NAV3-SAVE "Scoping ViewModel instances to NavEntry objects"; REC "Use ViewModels at screen level" · ANDARCH-34 BG "Choose the right option", "Tasks initiated by the user" (with "Is it a short, critical task?"), "Tasks in response to an event", "Alternative APIs"; WM "Types of work" · ANDARCH-35 WM "Work constraints", "Robust scheduling"; OFF "WorkManager in offline-first apps" · ANDARCH-36 REC "Use Hilt" (Hilt, or manual DI in simple apps); DI "Automated dependency injection" · ANDARCH-37 REC "Scope to a component when necessary" · ANDSEC-22 PERM "Basic principles", "Workflow for requesting permissions", "Handle permission denial" · ANDA11Y-10 A11Y-TEST "Manual testing", "Testing using analysis tools" (ATF), "Automated testing" · ANDUI-71 (policy) ADAPT "Adaptive app compatibility checklists" (Tier 3 is the baseline) · AND-18 L10N "Create default resources", "Design your app to work in any locale"; LANG "Enable automatic per-app language support" · KTTEST-27 TEST "Decide the test category"; REC "Know what to test" · KTTEST-28 REC "Prefer fakes to mocks"; MOD "Test modules".

## Tools

The rules cite these tools' checks; a check counts only when the project runs the tool with that check enabled.

- Android Lint: https://developer.android.com/studio/write/lint
- detekt, with type resolution (`detektMain`); checks marked `(opt-in)` are inactive in the default config: https://detekt.dev/docs/rules/potential-bugs, https://detekt.dev/docs/rules/exceptions, https://detekt.dev/docs/rules/coroutines, https://detekt.dev/docs/rules/empty-blocks, https://detekt.dev/docs/rules/comments
- ktlint and compose-rules: https://github.com/pinterest/ktlint, https://mrmans0n.github.io/compose-rules/rules/
- modules-graph-assert: https://github.com/jraska/modules-graph-assert
- Dependency Analysis Gradle Plugin: https://github.com/autonomousapps/dependency-analysis-gradle-plugin
- Roborazzi (ATF): https://github.com/takahirom/roborazzi

## Exemptions and markers

One form per file type, keyed by the check's permanent id, always with a reason (KT-11). The form follows the file type, not whether the check is a tool rule yet: a planned check takes the id its future detekt or Lint rule will carry, so a marker never needs rewriting when the check lands. No reason, no exemption.

| Tool or file type | Form | Reason goes |
|---|---|---|
| Kotlin or Java source, any check (Lint, detekt, Konsist, compiler, project scan, planned) | `@Suppress("<CheckId>")` on its own line above the narrowest element; `@file:Suppress("<CheckId>")` for imports and file-level rules; several ids share one reason: `@Suppress("A", "B")` | `// reason: <why>` at the end of the annotation line, or on the line directly above |
| ktlint (and compose-rules) | `@Suppress("ktlint:standard:<rule-id>")` (`ktlint:compose:<rule-id>`); imports only at file level | same as Kotlin |
| XML (manifest, resources, layout) | `tools:ignore="<CheckId>"` on the element | `<!-- reason: <why> -->` on the line above |
| `build.gradle.kts`, `.gradle` | `//noinspection <CheckId>` on the line above the statement (detekt or project checks on `.kts` statements: `@Suppress`) | `// reason: <why>` on the line above the directive |
| `libs.versions.toml` | `#noinspection <CheckId>` (see the open item below the table) | `# reason: <why>` on the line above the directive |
| ProGuard and shrinker rules (`*.pro`, `*.cfg`) | `#suppress <CheckId>` | `# reason: <why>` on the line above the directive |
| Opt-in | `@OptIn(X::class)` | `// reason: <why>` on the same line |
| Skipped test | `@Ignore("<reason>")` / `@Disabled("<reason>")` | the annotation's argument |

**Open:** whether Lint reads `noinspection` comments in `libs.versions.toml`, and the exact spelling, is unverified; the `libs.versions.toml` row is provisional until it is run.

- **Ids:** the Lint issue id, the bare detekt rule id, the Konsist test name, or for a project or planned check the PascalCase id the rule cites (`*(planned check: X)*`); compiler names only where used (`UNCHECKED_CAST`, `DEPRECATION`).
- **Never on the directive line.** Lint matches every word after `//noinspection`, `#noinspection`, `#suppress` or `<!--suppress` as an id, alias or category, so a reason there can widen the suppression to every issue or a whole category.
- **Forbidden:** `// <check>-ok:` comment markers, `// ktlint-disable` (removed in ktlint 0.50), `//noinspection` in `.kt` files, `<!--suppress … -->` in XML, any text after the id on a directive line, `"all"`, Lint category names, detekt rule-set ids, `"ktlint"`, `@SuppressWarnings` in Kotlin, and `@SuppressLint` except where `@Suppress` is shown not to work (a bytecode Lint check), with a reason that says so.
- **One reader.** A project scan decides "exempt?" only through one shared reader modelled on detekt's `isSuppressedBy` (walk the annotated parents; accept `<Id>`, `detekt:<Id>`, `<ruleSet>:<Id>` and aliases), plus a reader for `tools:ignore` and the directives in non-Kotlin files. A text-only scan honours, until it is ported, only `@file:Suppress` and an `@Suppress` on the hit's line or directly above the statement that holds it: a subset of detekt, so markers stay valid.
- **Grammar check:** *(planned check: SuppressionHasReason)* finds every form above, requires the reason in its fixed position, rejects ids missing from a generated registry and rejects the forbidden forms.

## Planned checks

Not built yet; a rule cites one as `*(planned check: X)*` and stays review-only until it lands. A future `checks/` package (a Gradle composite build: a shared source-rules test and a convention plugin that applies lint severities, ktlint with compose-rules, the module-graph assert and the Kotlin ABI dump) takes the cheapest mechanism that holds a rule, in this order:

1. The compiler and visibility: `internal` data types, `explicitApi()`, `implementation` dependencies, the Kotlin Gradle plugin's `abiValidation` dump as the public-surface allow-list.
2. The module graph and dependency bans: modules-graph-assert, dependency allow-lists per source set, catalog bans.
3. An existing tool rule: Android Lint, compose-rules, detekt 2 once stable.
4. The source-rules test: Kotlin text with comments and strings blanked, then a token ban that honours `@Suppress("<CheckId>")` with a `// reason:` through the one shared reader ("Exemptions and markers"). A ban that is the rule's literal text is exact and may gate at once; a heuristic one stays advisory until it measures ≥80 %.
5. Konsist, for declaration shape (ViewModel surface, model mutability, DAO signatures), once Konsist 1.0.0 is stable and a project has enough sites to measure precision.
6. A custom lint detector, only where a resolved type matters, such as literal text passed to Compose `Text`.

Everything else stays a review item. **Entry rule:** a check in `checks/` fails a run only at ≥80 % measured precision in every consuming project (recorded privately per project) and cites an official source; until then it is advisory.

## Adopt

1. Pick the opt-in modules from [modules/README.md](modules/README.md). Write `buenzli.toml` at the project root (`repo`, `ref` = the pinned full SHA or a tag, `stacks = ["android"]`, `[modules] android = [...]`, optional `[overrides."android-<file>.md"] paths = [...]` where your folders differ; the format is in [core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 5), then run `buenzli fetch-rules --root <project>` (the `buenzli` binary built from a playbook checkout with `scripts/build-local` or `go build ./core/go/cmd/buenzli`; without `--root` it uses the current directory). It writes `.claude/rules/android-<file>.md`, the `core-*` rules and `glob-table.json`; run it with `--check` (same `--root`) in CI; it also deletes its own files that the config no longer produces. Fallback: the hand copy in [rules/README.md](rules/README.md).

   **Trying a local clone.** Set `repo = "/abs/path/to/clone"` (a relative path is relative to `--root`) and `ref` to a branch, tag or SHA that exists in it. `fetch-rules` fetches the committed state of that ref, so commit in the clone first; a plain folder that is not a git repository fails. To use the checkout's working tree instead, run with `BUENZLI_CHECKOUT=/abs/path/to/clone`: HEAD must be `ref`, and only `core/rules/`, `stacks/android/rules/` and `stacks/android/modules/` (the folders the script reads) must be clean: no uncommitted changes and no ignored files other than `__pycache__` (the header stamps the commit; details in `core/process/rule-delivery.md` section 5).
2. Install the plugin `agent-buenzli` ([root README](../../README.md#install)) for the rule-delivery log and the digest injection. Load Google's official `android-skills` for the area you edit; `android-agent.md` maps areas to skills, and a rule wins over a conflicting skill.
3. Verify: start a fresh session, edit one file per layer, and check with the `instructions-log` hook that each layer's rule file loaded ([core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 3); Android Lint and detekt/ktlint pass.

## Contributing

Propose a rule or report a problem in an issue, as the root [CONTRIBUTING.md](../../CONTRIBUTING.md) describes; pull requests are not accepted. Project detail stays in the project, never in `rules/`.

Later: plugin `buenzli-android` (detekt and Android Lint on the edited module, skills) and the `checks/` package above, after a precision pass. Until then use the official Android architecture guide (https://developer.android.com/topic/architecture), Android Lint and detekt/ktlint.
