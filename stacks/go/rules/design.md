---
paths:
  - "docs/**/specs/*.md"
  - "docs/**/plans/*.md"
---
<!-- stacks/go/rules/design.md · loads on specs and plans · the decisions a Go spec or plan records before code; the code rules they point at load on the code -->

# Design decisions in a Go spec

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

Each rule names a decision the spec (or, where the spec leaves it open, the plan) writes down before code; the ids in brackets are the code rules that hold the detail. The neutral spec rules (`core-spec.md`) still apply: a Go change without screens (a library, a command, a hook) writes SPEC-01's `not applicable: <reason>` line, and the decisions below are what it records instead. With `[spec] ui = false` it has, in place of that line, the section `## Structure and boundaries` of SPEC-10 (GODESIGN-01 to GODESIGN-04 say what a Go spec records there) or SPEC-10's not-applicable line. A section that does not apply says so in one line with the reason.

## Package layout

- **GODESIGN-01** The spec lists every package the change adds or changes, with one line of responsibility each, and marks which ones other modules may import; every other package sits under `internal/`, commands under `cmd/<name>/` when there are several or the module also exports packages (GO-45).
- **GODESIGN-02** The spec states the module the change lives in, and adds a second module only for code that is versioned and released on its own.

## API shape

- **GODESIGN-03** For each package other modules import, the spec lists the exported names it adds or changes, and states the module's major version (v0 or v1 and later); a breaking change to a v1 or later module is a new major version path (`/v2`).
- **GODESIGN-04** The spec states how each exported API grows without breaking callers: a new function beside the old one, or a new field in an options or config struct (GO-54, GO-55, GO-56).

## Error strategy

- **GODESIGN-05** Per package boundary, the spec names the failures callers branch on, each as a sentinel (`errors.Is`) or a type (`errors.AsType`, Go 1.26; `errors.As` for a lower `go` line), and every other failure stays opaque, added to with `%v` (GOERR-16, GOERR-17).
- **GODESIGN-06** The spec names the layer that logs an error (all others return it) and each place a panic is recovered: a package's own exported entry, one crash guard per process or goroutine boundary, or a call into a third-party dependency known to panic on bad input (GOERR-07, GOERR-10).

## Context and cancellation

- **GODESIGN-07** The spec names the entry points that create a ctx (`main`, an incoming request, tests), each work item detached with `context.WithoutCancel`, and each call that gets its own timeout, with the value (GOCONC-03, GOCONC-04).
- **GODESIGN-08** The spec states what a cancelled or timed-out operation leaves behind (a partial file, a child process, a write whose outcome is unknown: WRITE-01) and how the code cleans it up or reports it.

## Concurrency

- **GODESIGN-09** The spec lists every goroutine the design starts, with its owner, how it exits and who waits for it (GOCONC-10); an API is synchronous unless the spec says why not (GOCONC-11).
- **GODESIGN-10** The spec names the state that goroutines share and what guards it (GOCONC-14), and the bound on parallel work (`errgroup` `SetLimit`, or without that dependency a fixed worker count or a semaphore; GOCONC-12).

## Configuration and logging

- **GODESIGN-11** The spec states where configuration is read (flags in `main` or the command's entry function, GO-43; environment and files read at the same entry) and the config struct or parameters that carry it down; no package-level configuration variable (GO-08).
- **GODESIGN-12** The spec names the logger (`log/slog`), how it reaches the code (a field or parameter, not a package-level logger of the project's own) and the values redacted through `slog.LogValuer` (GOSEC-08).

## Testing seams

- **GODESIGN-13** The spec names the test seam for each dependency the code under test reaches (a field, a parameter or a consumer-side interface; GOTEST-11, GO-21), never a package variable a test overwrites.
- **GODESIGN-14** The spec names the parsers and decoders of untrusted input that get a fuzz test (GOTEST-16) and the timing-dependent code tested in a `synctest` bubble or against an injected fake clock (GOTEST-17).
- **GODESIGN-15** `(policy)` Before a task that replaces or restructures code whose output other code or users consume (bytes written, a file format, an exported result), the plan has an earlier task that adds a characterization test pinning that output, green on the old code (for a command: GOTEST-19). *prevents* a rewrite that changes output nobody noticed.

## Command shape

Applies when the module has commands. GO-48 to GO-51 are rules of the `cli` module.

- **GODESIGN-16** The spec lists the subcommands with their flags, and the stdout, stderr and exit-code contract of each (GO-48, GO-50).
- **GODESIGN-17** The spec states the command's testable entry, its signal handling and where its version comes from (GO-44, GO-49, GO-47, GO-46).

## Dependencies, input and generics

- **GODESIGN-18** The spec lists each new dependency with the reason the standard library cannot meet it (GO-10, GODEP-07), and any change to the `go` or `tool` directives (GODEP-02, GODEP-05).
- **GODESIGN-19** The spec lists every input from outside the process (files, paths, network, environment, subprocess output) with its size bound and the safe API it goes through (GOSEC-02, GOSEC-03, GOSEC-04, GOSEC-06, GOSEC-07).
- **GODESIGN-20** The spec names each type parameter it adds with the duplicated code it removes; without that, it adds none (GO-22).

## Per stack

| Neutral term | Go |
|---|---|
| Screen | an HTTP handler and its template (most Go specs have none: SPEC-01's not-applicable line, or with `[spec] ui = false` SPEC-10) |
| SPEC-03, SPEC-04 | the "must not see" filter is one function in the domain package, not in a handler or template |
| SPEC-05 | the least-mechanism order: language, standard library, dependency (GODESIGN-18) |
| SPEC-07 | subcommands share one entry shape (`Main`, GO-49 in the `cli` module) |
