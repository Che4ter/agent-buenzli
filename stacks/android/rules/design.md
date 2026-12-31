---
paths:
  - "docs/**/specs/*.md"
  - "docs/**/plans/*.md"
---
<!-- stacks/android/rules/design.md · loads on specs and plans · the decisions an Android spec or plan records before code; the code rules they point at load on the code -->

# Design decisions in an Android spec

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

Each rule names a decision the spec (or, where the spec leaves it open, the plan) writes down before code; the ids in brackets are the code rules that hold the detail. The neutral spec rules (`core-spec.md`) still apply: an Android change with screens fills SPEC-01's flow table (the "Per stack" table below maps its columns), and a change without screens (a sync job, a data module) writes SPEC-01's `not applicable: <reason>` line and records the decisions below instead. With `[spec] ui = false` it has, in place of that line, the section `## Structure and boundaries` of SPEC-10 (ANDARCH-23 to ANDARCH-25 say what an Android spec records there) or SPEC-10's not-applicable line. A section that does not apply says so in one line with the reason.

## Modules and layers

- **ANDARCH-23** The spec lists every module the change adds or changes (app, feature, core, data, model, test), with one line of responsibility each and the modules it depends on, in a graph with no feature-to-feature edge (ANDARCH-09); a project that takes Now in Android's `feature:*:api` / `feature:*:impl` split says so in the spec and names the change to the modules-graph-assert `restricted` config that allows edges to `api` modules only (ANDARCH-01, ANDARCH-09, ANDARCH-11).
- **ANDARCH-24** The spec marks each new module as pure Kotlin or Android, and a module that needs no Android resources, manifest or framework API is pure Kotlin (ANDARCH-10, ANDARCH-15).
- **ANDARCH-25** Per layer, the spec names what the change adds: the repositories and their data sources, any use case with the reason it is needed, the ViewModels, and the model type each layer hands up (ANDARCH-02, ANDARCH-04, ANDARCH-05, ANDARCH-07).

## UI state

- **ANDARCH-26** For each screen, the spec writes its UiState: the fields, or the sealed cases (loading, content, error) when they exclude each other, and the repository streams it is derived from (ANDUI-01, ANDUI-02, KT-03).
- **ANDARCH-27** For each screen, the spec lists the user actions and what each result (saved, failed, navigate) changes in the UiState, so no one-off event channel is needed (ANDUI-04, ANDUI-07).
- **ANDARCH-28** The spec names the state that survives configuration change and process death (text input, selection, scroll, the back stack), which input is a secret and is not saved (ANDSEC-23), and where each lives: saved state (`rememberSaveable`, `SavedStateHandle`), the ViewModel, or local storage (ANDUI-12, ANDUI-34).

## Data and offline

- **ANDARCH-29** For each data type, the spec names its local source of truth and its store (Room, DataStore, file), or states that it is network-only and why (ANDDATA-01, ANDDATA-02).
- **ANDARCH-30** For each data type it writes, the spec picks online-only, queued or lazy, and states what the user sees when it fails or the device is offline (ANDDATA-03, ANDUI-06).
- **ANDARCH-31** The spec states the sync model (pull, push or hybrid), what starts a sync, and the conflict policy, with the server as the final truth (ANDDATA-04, ANDDATA-05, ANDDATA-08).

## Navigation

- **ANDARCH-32** The spec lists the destinations the change adds, each with its navigation key, the ids the key carries and the module that holds the key (the app module as the mediator or the target feature's own module; a feature `api` module only under the split ANDARCH-23 records), plus any deep link it accepts, and where back leads from each, also when a link, a notification or a widget opened it (ANDARCH-08, ANDARCH-09, ANDUI-63, ANDUI-64).
- **ANDARCH-33** The spec states each ViewModel's scope: its navigation entry, cleared when the entry is popped, or a wider owner with the reason (ANDUI-09, ANDUI-65).

## Background work

- **ANDARCH-34** For each piece of work that outlives an action, the spec picks the API by the official decision tree for user-initiated and event-triggered tasks: asynchronous work (coroutines) when it may stop with the app, WorkManager when it must continue and may be deferred, an alternative API such as a user-initiated data transfer job (API 34+, AND-15) before a foreground service, and a foreground service (`shortService` for short critical work) only when the work must not be deferred or interrupted (AND-15, KTCORO-03).
- **ANDARCH-35** For each WorkManager job, the spec states its unique name and existing-work policy, its constraints, and what makes it safe to retry (ANDDATA-14, ANDDATA-15).

## Dependency injection

- **ANDARCH-36** The spec names the project's DI choice (manual, Metro, Hilt or Koin: [Choosing dependency injection](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/android/README.md#choosing-dependency-injection)) from the decision record that made it; a spec that changes the choice records the new one with its reason (ANDARCH-13).
- **ANDARCH-37** The spec lists each new object that holds shared mutable state or is expensive to build, with the container it lives in once (the app, a flow such as a signed-in session, or a navigation entry) (ANDARCH-14, ANDDATA-06).

## Permissions

- **ANDSEC-22** The spec lists each runtime permission the change needs, the user action that requests it, and what the feature still does when it is denied (ANDSEC-01, ANDSEC-02, ANDSEC-03).

## Accessibility, adaptive layout and localization

- **ANDA11Y-10** Per new screen, the spec names the main flows that must be completed with TalkBack and with Switch Access, and the automated checks the screen gets (ATF on its screenshots, a large-font variant) (ANDA11Y-06, ANDA11Y-07).
- **ANDUI-71** `(policy)` The spec names the adaptive quality tier its screens meet (Tier 3 adaptive ready at least) and, for each screen with layout branches, the layout per window size class (ANDUI-33, ANDUI-36).
- **AND-18** The spec lists the shipped locales, the default locale of `res/values`, whether one of them is right-to-left, and who supplies the translations of new strings before release (AND-01, AND-03, AND-05).

## Test strategy

- **KTTEST-27** Per layer, the spec names the tests the change adds (ViewModel and repository unit tests, component and screenshot tests for screens, a navigation test, a benchmark when startup or a main scroll changes), each at the lowest pyramid layer that answers the question (KTTEST-01, KTTEST-09, KTTEST-13).
- **KTTEST-28** The spec names the fake for each dependency of the code under test (data sources, clock, dispatchers) and the module that holds the shared fakes (KTTEST-03, KTTEST-10).

## Per stack

| Neutral term | Android |
|---|---|
| Screen | a stateful `XRoute` and its stateless `XScreen` (ANDUI-13), one navigation entry |
| Route, access scope | the navigation key and the module that holds it (ANDARCH-32) |
| Reads from; Updated by | the repository `Flow` the UiState derives from (ANDDATA-02); a local change updates every reader, so the topic column names that flow |
| Writes through, dedupe key | the repository `suspend` function and its write strategy (ANDARCH-30) |
| SPEC-03, SPEC-04 | one route per audience; the "must not see" filter is one repository or use-case function with its own test, never a composable |
| SPEC-05 | the reused mechanism is an existing repository, container or Jetpack library, named with its module |
| SPEC-07 | the same job on two screens shares one stateless composable |
| SPEC-08 trace test, query-count test | a ViewModel test plus the navigation test (KTTEST-01); query count: a DAO test on a real in-memory database (KTTEST-18), or `none: <reason>` |
