---
paths:
  - "**/settings.gradle.kts"
  - "**/build.gradle.kts"
  - "**/model/**"
  - "**/domain/**"
  - "**/src/{main,*Main}/**/data/**"
  - "**/data/src/{main,*Main}/**"
  - "**/*Repository.kt"
  - "**/*UseCase.kt"
  - "**/*ViewModel.kt"
  - "**/*Activity.kt"
---
<!-- stacks/android/rules/architecture.md · loads on module build files and model, domain, data, repository, use-case, ViewModel and activity code -->

# Architecture and modules

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. UI layer: `android-ui-layer.md`. Data layer: `android-data.md`. Dependency injection: the rules at the end of this file hold for every DI choice; the container, entry-point and worker rules are in module `android-di-manual.md`.

## Layers

- **ANDARCH-01** Layers are UI, an optional domain layer, and data; dependencies point downward only (UI → domain → data). *(check: modules-graph-assert allowed/restricted)*
- **ANDARCH-02** Data is exposed through repositories, even with a single source; the repository interface and its implementation both live in the data layer. *(planned check: RepositoryInDataLayer)*
- **ANDARCH-03** UI types (composables, ViewModels) never touch a data source: no DAO, database, DataStore, HTTP client, location or connectivity API. *(planned check: NoDataSourceInUi)*
- **ANDARCH-04** `(policy)` No use-case classes until two ViewModels share the logic or one ViewModel grows too complex; put pure logic first as plain functions in the model module. A use case sits above data and has one public `operator fun invoke`. *(planned check: UseCaseSingleInvoke)*
- **ANDARCH-05** `(policy)` Pure types (models, value classes, pure functions on them) live in a model module that depends on no other app module. *(check: modules-graph-assert restricted)*

## Boundaries

- **ANDARCH-06** Data-layer internals (entities, DAOs, network models, mappers) are `internal` to the data module; it exposes only repository interfaces, their factory or container, and model types. *(planned check: DataInternalsAreInternal)*
- **ANDARCH-07** In a non-trivial app each layer has its own model (network model → entity → model → UiState rows), mapped in the layer that owns the source type. *(planned check: NoDtoInUi)*
- **ANDARCH-08** The app has a single activity. *(planned check: SingleActivity)*
- **ANDARCH-09** Feature modules talk through navigation keys and ids, never by sharing objects or ViewModels; no feature depends on another feature. *(check: modules-graph-assert restricted)*
- **ANDARCH-10** Pure-Kotlin modules (model, domain) import no `android.*` and no Android-only `androidx.*`; allow-list KMP-ready androidx artifacts by name. *(planned check: NoAndroidInPureModules)*
- **ANDARCH-11** `(policy)` The module graph height stays under the project's stated limit, so it stays a tree and not a chain. *(check: modules-graph-assert maxHeight)*
- **ANDARCH-12** Name implementations by what makes them different (`OfflineFirstNoteRepository`); a `Default` prefix only when nothing else fits; test doubles start with `Fake` (KTTEST-10). *(planned check: FakePrefixInTestSources)*

## Dependency injection (any DI choice)

- **ANDARCH-13** Constructor injection everywhere; a class never fetches its own dependencies (no service locator, no `LocalContext` reach into the container). Only composition roots read a container: the Application, the activity before `setContent`, navigation entries, and the `WorkerFactory`. *(planned check: NoServiceLocatorOutsideRoots)*
- **ANDARCH-14** A type that holds shared mutable state or is expensive to build exists once per container (a `val`, or `by lazy` when it is costly or rarely used); everything else is built fresh where it is needed.
- **ANDARCH-15** `(policy)` Library and core modules are DI-free: no DI framework imports or annotations, only constructors. A container in a shared module is plain Kotlin and takes platform objects (driver, file paths, `Context`-built pieces) as constructor parameters. *(planned check: NoDiFrameworkInLibraries)*
