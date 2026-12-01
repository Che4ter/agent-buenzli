---
paths:
  - "**/src/{main,*Main}/**/ui/**/*.kt"
  - "**/ui/src/{main,*Main}/**/*.kt"
  - "**/*Screen.kt"
  - "**/*Route.kt"
  - "**/*Component*.kt"
  - "**/src/{main,*Main}/**/designsystem/**/*.kt"
  - "**/designsystem/src/{main,*Main}/**/*.kt"
---
<!-- stacks/android/rules/compose.md · loads on UI code (`ui/` Kotlin, screens, routes, components) and the design system -->

# Compose

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. ViewModel and state rules: `android-ui-layer.md`. Motion: `android-motion.md`.

## Screens and parameters

- **ANDUI-13** Each screen is a stateful `XRoute` that receives its ViewModel (built in the navigation entry, by the project's DI choice; manual DI: ANDARCH-20) and calls a stateless `XScreen(uiState, onX…)`; previews and screenshots render the stateless one. *(planned check: RouteScreenSplit)*
- **ANDUI-14** Never pass a ViewModel below the route; pass state and individual lambdas. *(check: ktlint compose:vm-forwarding-check)*
- **ANDUI-15** Every UI-emitting composable has `modifier: Modifier = Modifier` as its first optional parameter, applied once at the root. *(check: ktlint compose:modifier-missing-check, compose:modifier-without-default-check, compose:modifier-reused-check)*
- **ANDUI-16** Parameter order: required, `modifier`, optional, trailing content lambda. *(check: ktlint compose:param-order-check)*
- **ANDUI-17** No `MutableState`, `State` or mutable collections as parameters; hoist the value and a callback. *(check: ktlint compose:mutable-state-param-check, compose:state-param-check, compose:mutable-params-check)*
- **ANDUI-18** A composable emits one root layout and does not return a value while emitting. *(check: ktlint compose:multiple-emitters-check, compose:content-emitter-returning-values-check)*
- **ANDUI-19** `CompositionLocal` is for tree-wide, implicitly provided values (theme, density), never for business data. *(check: ktlint compose:compositionlocal-allowlist)*
- **ANDUI-20** Consume the Scaffold `innerPadding`. *(check: lint UnusedMaterial3ScaffoldPaddingParameter)*
- **ANDUI-21** A `@Composable` returning `Unit` is a PascalCase noun; a composable returning a value is camelCase. *(check: ktlint compose:naming-check; lint ComposableNaming)*

## State and effects

- **ANDUI-22** State created in composition is remembered. *(check: lint UnrememberedMutableState, RememberInComposition; ktlint compose:remember-missing-check)*
- **ANDUI-23** No coroutine launch or flow operator in the composition body; use effects, or `rememberCoroutineScope` inside callbacks. *(check: lint CoroutineCreationDuringComposition, FlowOperatorInvokedInComposition)*
- **ANDUI-24** No backwards writes: never write state after reading it in the same composition.
- **ANDUI-25** Give effects correct keys; never capture a changing value in `LaunchedEffect(Unit)` without `rememberUpdatedState`.
- **ANDUI-26** No `Modifier.composed {}`; write `Modifier.Node` modifiers. *(check: ktlint compose:modifier-composed-check)*

## Performance

- **ANDUI-27** Wrap expensive work (sorting, formatter creation) in `remember(keys)` or move it to the ViewModel; do not `remember` trivial reads.
- **ANDUI-28** Lazy lists use stable, Bundle-saveable `key`s (never the index or `hashCode`) and `contentType` for mixed items. *(planned check: LazyItemsHaveKey)*
- **ANDUI-29** Read fast-changing state and animated values in lambda modifiers (`offset {}`, `drawBehind {}`, `graphicsLayer {}`) or through `derivedStateOf`, so they skip composition. *(check: lint FrequentlyChangingValue, annotated APIs only)*
- **ANDUI-30** Add no `@Immutable`, `@Stable`, `ImmutableList` or stability-config entry without a benchmark showing the gain; strong skipping is on by default. *(planned check: StabilityAnnotationNeedsMarker)*
- **AND-10** Run Compose compiler reports only when diagnosing; do no stability work without a measurement.

## Previews

- **ANDUI-31** Previews are `private`; use one multipreview annotation per form-factor set. *(check: ktlint compose:preview-public-check)*
