---
paths:
  - "**/*ViewModel.kt"
  - "**/*UiState*.kt"
  - "**/*Screen.kt"
  - "**/*Route.kt"
---
<!-- stacks/android/rules/ui-layer.md · loads on ViewModel, UiState, screen and route code -->

# UI layer, ViewModels and state

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Route and Screen split: ANDUI-13, ANDUI-14 in `android-compose.md`. Where ViewModels are created: in the navigation entry or by the project's DI library; with manual DI, ANDARCH-20 in module `android-di-manual.md`.

## State out

- **ANDUI-01** A ViewModel exposes its screen state as one `val uiState: StateFlow<XUiState>` (immutable, KT-02); add a second stream only for unrelated data. *(planned check: ViewModelExposesStateFlow)*
- **ANDUI-02** Stream-derived state is built with `combine(…).stateIn(viewModelScope, SharingStarted.WhileSubscribed(5_000), XUiState.Loading)`; the initial value is an explicit `Loading` state, never an empty `Ready`. *prevents* a cold start that flashes "nothing here". *(planned check: StateInWhileSubscribed)*
- **ANDUI-03** The UI collects with `collectAsStateWithLifecycle()`, never `collectAsState()`, and never reads `StateFlow.value` in composition. *(check: lint StateFlowValueCalledInComposition)*
- **ANDUI-04** No one-off events from ViewModel to UI: no `Channel` or `SharedFlow` event streams. A result (saved, failed, navigate) becomes state that the UI consumes and then reports back with an action. *(planned check: NoEventChannelsInViewModel)*
- **ANDUI-05** UiState holds data, not strings that need `Resources`; resolution in the composable: AND-02.
- **ANDUI-06** An error shown to the user is a string resource chosen from the error kind in one mapping (WRITE-05), never `exception.message`. *prevents* untranslated text and leaked internals. *(planned check: NoExceptionMessageInUi)*

## Actions in

- **ANDUI-07** Actions enter the ViewModel as plain method calls; the ViewModel launches the coroutine and exposes no `suspend fun` for business work. *(planned check: NoPublicSuspendInViewModel)*
- **ANDUI-08** A ViewModel holds no `Context`, `Resources`, `Activity` or lifecycle types and never extends `AndroidViewModel`. *(planned check: ViewModelNoAndroidTypes)*
- **ANDUI-09** ViewModels exist only at screen level (route or navigation entry), unless a complex composable scopes its own with `rememberViewModelStoreOwner()`; reusable components use plain state holders (passing: ANDUI-14).
- **ANDUI-10** `(policy)` No loads, collectors or sync started in `init`: derive state from flows, trigger a refresh from an action or a lifecycle effect. App-wide sync starts from the app scope (ANDDATA-08), not from any ViewModel.
- **ANDUI-11** Screen lifecycle work uses `LifecycleStartEffect`, `LifecycleResumeEffect` or `repeatOnLifecycle`, never an `onResume` override. *(planned check: NoLifecycleOverridesInActivity)*
- **ANDUI-12** UI element state (sheet open, scroll position, text field draft) lives in `rememberSaveable` or a plain state holder in the route; screen state lives in the ViewModel. A secret (password, PIN, decrypted text) never goes into `rememberSaveable` or `rememberTextFieldState()`, which saves its text too: hold it in `remember { TextFieldState() }` or the ViewModel (ANDSEC-23).
