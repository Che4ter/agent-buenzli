---
paths:
  - "**/navigation/**"
  - "**/*EntryProvider*.kt"
  - "**/*Route.kt"
  - "**/*NavKey*.kt"
---
<!-- stacks/android/modules/navigation3.md · navigation, entry-provider, route and nav-key code (opt-in) -->

# Navigation 3

**Use when:** the app navigates with `androidx.navigation3` (`NavDisplay`, `NavKey`, `entryProvider`). Skip it for apps on Navigation 2 (`NavHost`).

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Motion on `NavDisplay`: ANDUI-51, ANDUI-52. Back: ANDUI-59.

- **ANDUI-63** Keys are `@Serializable` and implement `NavKey`; the back stack comes from `rememberNavBackStack` (or a typed `rememberSerializable` wrapper). *(planned check: NavKeysSerializable)*
- **ANDUI-64** Keys carry ids, never objects or large data. *(planned check: NavKeyPropertiesArePrimitive)*
- **ANDUI-65** `NavDisplay` gets `rememberSaveableStateHolderNavEntryDecorator()` and `rememberViewModelStoreNavEntryDecorator()`, so a ViewModel is cleared when its entry is popped.
- **ANDARCH-22** `(policy)` Write the `entryProvider { }` as plain Kotlin, one extension function per feature, with no DI-library DSL (ViewModels in entries: ANDARCH-20).
- **ANDUI-66** Navigation clicks call lambdas guarded by `dropUnlessResumed`, so a second tap during a transition does not push twice. *(planned check: NavLambdaDropUnlessResumed)*
- **ANDUI-67** With Navigation 3, rely on `NavDisplay`'s built-in predictive back; at the root, `onBack` does not consume the event, so the system back-to-home animation plays (ANDUI-59).
- **ANDUI-68** `(policy)` Keep the navigation bar or rail outside `NavDisplay` (`NavigationSuiteScaffold` around it) so the chrome does not animate with the content.
- **ANDUI-69** Retired: merged into ANDUI-67; see ANDUI-67.
- **ANDUI-70** `(policy)` Pass a result back to a previous entry as state: `ResultEventBus.conflateAsState` (Navigation 3 1.2.0+, with `rememberResultEventBusNavEntryDecorator()` on `NavDisplay`), or a shared repository; no `ResultEffect` event handler. The bus is in memory: a result that must survive activity recreation or process death is stored with `rememberSaveable`, a `SavedStateHandle` or in the `NavKey`. See ANDUI-04.
