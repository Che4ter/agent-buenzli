<!-- stacks/android/rules/digest.md · always loaded (no paths:) · the rules that matter most; each line cites the ids that hold the detail; lines naming a module rule apply when the project takes that module. With android-kotlin.md inside the ~40-line budget. -->

# Rules digest

1. Layers are UI, an optional domain layer, and data, pointing downward only; UI never touches a data source; pure types live in a model module. (ANDARCH-01, ANDARCH-03, ANDARCH-05)
2. A screen's state is one immutable `StateFlow<XUiState>` with an explicit `Loading` state, collected with `collectAsStateWithLifecycle()`; no one-off event channels from ViewModel to UI. (ANDUI-01, ANDUI-02, ANDUI-03, ANDUI-04)
3. A stateful Route plus a stateless Screen; a ViewModel is never passed below the route, holds no `Context` and starts no load or sync in `init`. (ANDUI-13, ANDUI-14, ANDUI-08, ANDUI-10)
4. Dispatchers are injected; no `GlobalScope`; suspend functions are main-safe. (KTCORO-01, KTCORO-03, KTCORO-02)
5. Never swallow `CancellationException`; catch specific exceptions; expected failures are typed values. (KT-08, KT-07, KT-12)
6. The local database is the single source of truth; reads are `Flow`, writes are `suspend`; wire models, entities and DAOs stay `internal` to the data layer. (ANDDATA-01, ANDDATA-02, ANDARCH-06, ANDDATA-09)
7. Every user-visible string is a resource in every shipped locale; Material 3 components and theme roles only; own animations take the motion scheme's specs. (AND-01, ANDUI-39, ANDUI-40, ANDUI-47)
8. Every interactive element has a 48 dp target, a label and a role; insets are applied once; back goes through the navigation library. (ANDA11Y-01, ANDA11Y-02, ANDA11Y-03, ANDUI-57, ANDUI-59)
9. Lazy items get stable keys; no coroutine launch or flow operator in the composition body. (ANDUI-28, ANDUI-23)
10. Tests: fakes over mocks; assert `StateFlow.value`; no real-time waits. (KTTEST-03, KTTEST-04, KTTEST-05)
11. `internal` by default; explicit API mode in library modules; every version lives in the version catalog. (KT-01, GRADLE-09, GRADLE-01)
12. No PII in logs, one log wrapper; components are not exported unless another app must start them. (ANDSEC-16, ANDSEC-17, ANDSEC-05)
13. Constructor injection everywhere. (ANDARCH-13) With manual DI: one hand-written container per layer. (ANDARCH-16)
14. Look up Android and Jetpack APIs with `android docs search` (no Android CLI: developer.android.com) and cite the URL; load the area's official skill before the first edit (table in `android-agent.md`); a rule wins over a conflicting skill. (AND-12, AND-13)
15. Exempt a site only with `@Suppress("<CheckId>") // reason: <why>` on its own line (planned checks: the id the rule names; non-Kotlin files: the Lint form, reason on the line above); no reason, no exemption. (KT-11)
16. A spec or plan records the Android design decisions (modules, UI state, offline policy, navigation, background work, DI, permissions, accessibility and locales, tests) of `android-design.md` before code. (ANDARCH-23 to ANDARCH-37, ANDSEC-22, ANDA11Y-10, ANDUI-71, AND-18, KTTEST-27, KTTEST-28)

For X read Y: project conventions, test strategy and decisions in the project's own docs and overlays; DI, navigation or database choice in the stack's `modules/`.
