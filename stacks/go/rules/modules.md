---
paths:
  - "**/go.mod"
  - "**/go.sum"
  - "**/go.work"
  - "**/staticcheck.conf"
---
<!-- stacks/go/rules/modules.md · loads on go.mod, go.sum, go.work and staticcheck.conf at any depth · replace, major versions and retract for imported modules: module go-library.md -->

# Modules, dependencies and the gate

- **GODEP-01** Run `gofmt -l`, `go vet ./...`, staticcheck (with the stack's `staticcheck.conf`), `go test -race ./...` and govulncheck in CI, and fail it on any finding; pin staticcheck and govulncheck with the `tool` directive (`go get -tool …`, Go 1.24) and run them as `go tool …`. *(review: does CI run all five and fail on a finding?)*
- **GODEP-02** Set the `go` directive to the oldest Go release the module supports.
- **GODEP-03** Use no standard-library symbol newer than the `go` directive; `go test` reports such symbols too (Go 1.27). *(check: go vet stdversion)*
- **GODEP-04** Write a `toolchain` line only in the main module, to suggest the development toolchain.
- **GODEP-05** Declare development tools with `tool` directives and run them with `go tool <name>`, or pin the version in the command (`go run <pkg>@<version>`); never through a `tools.go` blank-import file.
- **GODEP-06** Keep `go.mod` and `go.sum` tidy: `go mod tidy -diff` prints nothing. *(planned check: go mod tidy -diff)*
- **GODEP-07** Add a dependency only with a stated reason the standard library cannot meet. *(review: what does this dependency do that the standard library cannot?)*
- **GODEP-08** Fix a reachable vulnerability by upgrading the module or by no longer calling the vulnerable symbol; findings cannot be silenced. *(check: govulncheck)*
- **GODEP-09** Build and test with the latest minor release of a supported Go toolchain (the `go` directive stays per GODEP-02), and review each dependency update before taking it.
- **GODEP-10** Fetch private modules through `GOPRIVATE`; never turn off checksum verification (`GOSUMDB=off`) or use `GOINSECURE` to reach them.
- **GODEP-14** Run `go fix ./...` after each toolchain bump, as its own commit (Go 1.26); CI runs `go fix -diff ./...` and fails on output. *(check: go fix -diff ./...)*
