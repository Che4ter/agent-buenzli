---
paths:
  - "**/cmd/**/*.go"
  - "**/main.go"
---
<!-- stacks/go/rules/commands.md · loads on command code (cmd/ at any depth, every main.go) · subcommands, flag sets and the output contract: module go-cli.md -->

# Commands

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

- **GO-43** Define flags only in `package main` or a command's entry function (GO-49), never as a side effect of importing a library package; pass the parsed values down as a config struct or parameters.
- **GO-44** `(policy)` Keep `main` thin: parse the arguments, build the dependencies, call one function that returns an exit code, and pass that code to `os.Exit`.
- **GO-45** Put each command in `cmd/<name>/` once the module has several commands, or a command beside importable packages; a module with a single command may keep its `main` package at the root, so never move it out of there for that alone. Code the commands share but do not export goes in `internal/`.
- **GO-46** Keep the version in one string variable set at link time (`-ldflags "-X <importpath>.version=…"`, the variable uninitialised or set to a constant default such as `"dev"`) or read it with `runtime/debug.ReadBuildInfo`; never keep copies in several packages.
- **GO-47** Shut down on signals with `signal.NotifyContext` in `main`, and pass that ctx down to the work.
