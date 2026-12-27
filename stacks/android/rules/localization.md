---
paths:
  - "**/src/{main,*Main}/**/ui/**/*.kt"
  - "**/ui/src/{main,*Main}/**/*.kt"
  - "**/*Screen.kt"
  - "**/*Route.kt"
  - "**/*Component*.kt"
  - "**/res/values*/**"
  - "**/res/resources.properties"
  - "**/app/build.gradle.kts"
---
<!-- stacks/android/rules/localization.md · loads on value resources, UI code and the app build script -->

# Localization

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. State holds data, not formatted strings that need `Resources` (ANDUI-05).

- **AND-01** Every user-visible string is a resource present in every shipped locale. *(check: lint MissingTranslation, ExtraTranslation)*
- **AND-02** Build no sentence by concatenation; use format args (`%1$s`) and `plurals` for counts, resolved with `stringResource` / `pluralStringResource` in a composable. Pure formatting stays in a testable function. *(check: lint PluralsCandidate, StringFormatInvalid)*
- **AND-03** Per-app language: `generateLocaleConfig = true` with a `res/resources.properties`. *(check: lint MissingResourcesProperties, once generateLocaleConfig is on)*
- **AND-04** Format dates, numbers and currencies with the user's locale; no `Locale.US` or fixed pattern in UI formatting. *(check: structure test NoFixedLocaleInUi)*
- **AND-05** `(policy)` Test with the pseudolocales `en-XA` and `ar-XB` (debug `pseudoLocalesEnabled`); RTL must mirror. One screenshot per screen in `en-XA`. *(test: the en-XA screenshots)*
- **AND-06** Ambiguous strings carry a translator comment (`<!-- -->` or `description`).
