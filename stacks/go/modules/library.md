---
paths:
  - "/*.go"
  - "**/pkg/**/*.go"
  - "**/go.mod"
code: true
---
<!-- stacks/go/modules/library.md · root package, pkg/ and go.mod (opt-in) · generics and interfaces: go-api.md -->

# Libraries imported by other modules

**Use when:** other modules import this module. Skip it for a module that only builds commands or services.

- **GO-54** Grow an exported API by adding a function (`QueryContext` beside `Query`) or an options struct field, never by changing an exported signature.
- **GO-55** Never add a method to an exported interface that other modules may implement; add a new interface and check for it with a type assertion.
- **GO-56** Never add a non-comparable field (slice, map, func) to a comparable exported struct; callers may compare it with `==`.
- **GO-57** Give each new package's main API a runnable example (`func ExampleClient_Get()` with an `// Output:` comment in a `_test.go` file).
- **GODEP-11** Use `replace` and `exclude` only for local work in the main module; a published library never relies on them, since they are ignored when it is a dependency.
- **GODEP-12** Ship a breaking change to a v1 or later module under a new major version path (`example.com/mod/v2`).
- **GODEP-13** Withdraw a published bad version with a `retract` directive in a new release; never delete the tag.
