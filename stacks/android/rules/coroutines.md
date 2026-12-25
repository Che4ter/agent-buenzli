---
paths:
  - "**/*Repository.kt"
  - "**/*ViewModel.kt"
  - "**/*UseCase.kt"
  - "**/*Container.kt"
  - "**/src/{main,*Main}/**/data/**/*.kt"
  - "**/data/src/{main,*Main}/**/*.kt"
  - "**/domain/**/*.kt"
  - "**/sync/**/*.kt"
  - "**/work/**/*.kt"
  - "**/di/**/*.kt"
---
<!-- stacks/android/rules/coroutines.md · loads on repositories, ViewModels, use cases, containers, and data, domain, sync, work and di code (main and test sources in those folders) -->

# Coroutines and flows

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Cancellation and catching: KT-08, KT-07 in `android-kotlin.md`. detekt checks: see [Tools](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/android/README.md#tools).

- **KTCORO-01** Inject dispatchers as constructor parameters; never hard-code `Dispatchers.IO` or `Dispatchers.Default` inside a class body (a default parameter value is fine). *(check: detekt InjectDispatcher)*
- **KTCORO-02** Suspend functions are main-safe: the class that does blocking work moves it off the main thread with `withContext`; callers never wrap it.
- **KTCORO-03** No `GlobalScope`; work that must outlive a screen runs in an injected application scope owned by the app container. *(check: detekt GlobalCoroutineUsage (opt-in))*
- **KTCORO-04** The data and domain layers expose `suspend` functions for one-shot work and `Flow` for streams; never `suspend fun …(): Flow`. *(check: detekt SuspendFunWithFlowReturnType)*
- **KTCORO-05** Do not expose mutable flows: the `MutableStateFlow` is a private `_state`, the public `state` is read-only (`asStateFlow()`). *(planned check: NoPublicMutableFlow)*
- **KTCORO-06** Long loops call `ensureActive()` (or `yield()`); blocking calls are wrapped so they honour cancellation.
- **KTCORO-07** No `Thread.sleep` in coroutine code; use `delay`. *(check: detekt SleepInsteadOfDelay)*
- **KTCORO-08** Parallel work tied to a caller uses `coroutineScope` or `supervisorScope`; a `CoroutineScope(…)` is built only in a container or a test. *(planned check: NoCoroutineScopeConstructorOutsideDi)*
- **KTCORO-09** `(policy)` Name streams one way across the project, either nouns (`notes`), `observeNotes()` or the official optional `getNotesStream()`; do not mix.
- **KTCORO-10** A coroutine launched in `viewModelScope` catches the expected failures and reduces them into the UiState; no launch crashes the app.
