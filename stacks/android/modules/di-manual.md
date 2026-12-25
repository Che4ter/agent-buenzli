---
paths:
  - "**/di/**"
  - "**/navigation/**"
  - "**/*Container.kt"
  - "**/*Application.kt"
  - "**/*Activity.kt"
  - "**/*EntryProvider*.kt"
  - "**/*Worker*.kt"
---
<!-- stacks/android/modules/di-manual.md · containers, entry points, navigation entries and workers (opt-in) -->

# Dependency injection, manual

**Use when:** the project chose to wire its graph by hand (constructor injection plus hand-written containers) and recorded that choice; the choice and its criteria are in [Choosing dependency injection](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/android/README.md#choosing-dependency-injection). Skip it when the project uses Hilt, Metro or Koin; ANDARCH-13, ANDARCH-14 and ANDARCH-15 (now in `android-architecture.md`) still hold there, the container rules do not.

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Where ViewModels live: ANDUI-09. App scope: KTCORO-03.

ANDARCH-13, ANDARCH-14 and ANDARCH-15 (constructor injection, one instance per container, DI-free libraries) hold for every DI choice and live in `android-architecture.md`.

## Containers

- **ANDARCH-16** One hand-written container per layer, in the module that owns the types: a data container in the data module builds the database, network and repositories; the app container in `:app` builds the platform pieces and owns the data container. `:app` only assembles. *(planned check: BindingsInOwningModule)*
- **ANDARCH-17** The container exposes interfaces and models (repositories, use cases, the application scope), never data-layer internals (ANDARCH-06).
- **KTTEST-15** One test builds the real container with fakes and an in-memory database and asserts that each shared value is the same instance across two reads. *prevents* a repository with a `Mutex` built twice (ANDDATA-06).
- **ANDARCH-18** `(policy)` A container that passes about 150 lines splits into sub-containers per feature, or the project revisits its DI choice; it does not become a grab bag.
- **ANDARCH-19** Objects that must live only for one flow (a signed-in session, a multi-step form) get their own container, created when the flow starts and dropped when it ends; never a nullable `var` left behind on the app container.

## Entry points

- **ANDARCH-20** ViewModels are created inside their navigation entry: `entry<NoteKey> { key -> NoteRoute(viewModel { NoteViewModel(key.noteId, container.noteRepository) }) }`, with `rememberViewModelStoreNavEntryDecorator()` on `NavDisplay`; the nav key's ids are plain constructor arguments. Never `val vm = viewModel { … }` inside the Route (compose:vm-injection-check flags it). *(planned check: ViewModelCreatedInEntry)*
- **ANDARCH-21** Workers get their dependencies through a custom `WorkerFactory` that reads the app container, set in the Application's `Configuration.Provider` with the default WorkManager initializer removed.
- **KTTEST-16** Tests build the class under test, or the container, directly with fakes; no global or static graph to start and stop between tests.
