---
paths:
  - "**/contract/**"
  - "**/network/**"
  - "**/remote/**"
  - "**/*Dto.kt"
  - "**/*Serializer*.kt"
---
<!-- stacks/android/rules/serialization.md · loads on contract, network, remote and DTO code -->

# Wire models and serialization

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Layer models: ANDARCH-07.

- **ANDDATA-09** Wire models (generated or hand-written DTOs) are data internals (ANDARCH-06) of the data or contract module. *(check: modules-graph-assert restricted, when wire models have their own module)*
- **ANDDATA-10** Map wire model → model at one boundary, in mapper functions in the data module, each tested against recorded fixtures.
- **ANDDATA-11** Decoding is strict for required fields and tolerant of unknown ones (`ignoreUnknownKeys = true`; `coerceInputValues` only with a stated reason, and a coerced field is a reported loss, INPUT-01); the module uses one shared `Json` instance. *(planned check: SingleJsonConfig)*
- **ANDDATA-12** Serialization uses kotlinx-serialization, not Gson or reflective Moshi (the general rule: GRADLE-12). *(planned check: BannedReflectionSerializers)*
- **ANDDATA-13** `(policy)` When contract fixtures are shared with the backend they are the common truth: a contract change regenerates or updates the models and fixtures in the same commit. *(planned check: ContractDriftTest)*
