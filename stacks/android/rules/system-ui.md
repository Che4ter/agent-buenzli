---
paths:
  - "**/*Activity.kt"
  - "**/AndroidManifest.xml"
  - "**/navigation/**"
  - "**/*Screen.kt"
  - "**/*Sheet*.kt"
  - "**/*Dialog*.kt"
---
<!-- stacks/android/rules/system-ui.md · loads on activity, navigation, screen, sheet and dialog code and the manifest -->

# System UI: edge-to-edge and back

- **ANDUI-57** Call `enableEdgeToEdge()` in the activity and apply insets once, through Scaffold padding or M3 components, otherwise `windowInsetsPadding`; never stack them. Check the result with 3-button navigation.
- **ANDUI-58** Set `android:windowSoftInputMode="adjustResize"` and keep text fields reachable above the keyboard (`imePadding`). *(planned check: AdjustResizeRequired)*
- **ANDUI-59** Back goes through the navigation library. A custom `BackHandler` or `NavigationBackHandler` is enabled only while it has something to close; never intercept back at the root of the back stack. *(planned check: BackHandlerHasEnabledArg)*
- **ANDUI-60** Do not override `onBackPressed`; predictive back does not call it. *(check: lint GestureBackNavigation)*
- **ANDUI-61** Sheets, drawers and search bars use the M3 components, so predictive back animates for free.
- **ANDUI-62** Do not set `android:enableOnBackInvokedCallback="false"`; apps targeting Android 16 (API 36) or later get predictive back by default and need no opt-in.
