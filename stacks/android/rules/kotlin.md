---
paths:
  - "**/*.kt"
  - "**/*.kts"
---
<!-- stacks/android/rules/kotlin.md · loads on every Kotlin source and build script (with the digest, inside the ~40-line budget; see [the rule budget](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/android/README.md)) · KT-06 lives in android-gradle.md, KT-12 and KT-15 in android-data.md -->

# Kotlin

- **KT-01** Declarations are `private` or `internal` unless another module uses them; a module's public surface is deliberate. *(check: Kotlin Gradle plugin checkKotlinAbi, in modules with abiValidation)*
- **KT-02** Models that cross a layer are immutable: `val` only, read-only collection types, no `var` in data classes. *(check: detekt DataClassShouldBeImmutable (opt-in))*
- **KT-03** A closed set of states or results is a `sealed interface`, not an enum carrying optional payloads or a class with nullable flags; fields of a class that only make sense together are one such value in one field. *(review: can two fields contradict each other?)*
- **KT-04** A single-field wrapper for an id or a quantity is a `@JvmInline value class`; use a data class only for multi-field values.
- **KT-05** No `!!` outside tests; use `requireNotNull`/`checkNotNull` with a message, or handle the null. *(check: detekt UnsafeCallOnNullableType)*
- **KT-07** Catch specific exceptions (`IOException`, a serialization exception), never bare `Exception` or `Throwable`; a process boundary that must catch everything suppresses the check with a reason (KT-11). *(check: detekt TooGenericExceptionCaught)*
- **KT-16** `(policy)` Around the one non-suspending call of a library that throws undocumented unchecked exceptions on broken input (a parser of foreign files), catch `RuntimeException`, suppressed with a reason (KT-11), and return your own error.
- **KT-08** Never consume `CancellationException`: do not catch it, or rethrow it; no `runCatching` around suspend calls. *prevents* a cancelled coroutine that keeps running. *(check: detekt SuspendFunSwallowedCancellation (opt-in))*
- **KT-09** No empty catch blocks; a caught error is logged by its kind or turned into state. *(check: detekt EmptyCatchBlock)*
- **KT-10** `error()`, `check()` and `require()` only for programmer errors, always with a message.
- **KT-11** Exempt a site only with the native suppression of the check's own id and a reason; no reason, no exemption. Kotlin: `@Suppress("<CheckId>") // reason: <why>` on its own line above the narrowest element (statement or expression, else declaration, else `@file:Suppress` for imports and file-level rules); a reason too long for the line goes as `// reason: …` on the line directly above. The id is the Lint issue id, the bare detekt rule id, or the name of the row in the structure test (`NoDestructiveMigrationInMain`); ktlint uses `@Suppress("ktlint:standard:<rule>")`. Non-Kotlin files take the Lint form with `reason:` on the line above, never on the directive line (Lint reads trailing words as ids and categories): XML `tools:ignore="<CheckId>"`, Gradle `//noinspection <CheckId>`, TOML `#noinspection <CheckId>`, ProGuard `#suppress <CheckId>` ([Exemptions and markers](https://github.com/Che4ter/agent-buenzli/blob/main/stacks/android/README.md#exemptions-and-markers)). Opt-ins: `@OptIn(X::class) // reason: …`; skipped tests: `@Ignore("<reason>")`. Forbidden: `// <check>-ok:`, `// ktlint-disable` (removed in ktlint 0.50), `//noinspection` in `.kt`, text after the id on a directive line, `"all"`, Lint category names, detekt rule-set ids, `"ktlint"`, `@SuppressWarnings`, and `@SuppressLint` unless `@Suppress` is shown not to work (a bytecode Lint check). *(check: structure test SuppressionHasReason)*
