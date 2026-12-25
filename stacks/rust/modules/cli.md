---
paths:
  - "**/src/main.rs"
  - "**/src/bin/**/*.rs"
  - "**/src/cli.rs"
  - "**/src/cli/**/*.rs"
---
<!-- stacks/rust/modules/cli.md · loads on main.rs, bin/ and the cli module below src/ (opt-in) · paths and programs from outside input: rust-security.md -->

# Command-line tools

**Use when:** the project ships a program that is run from a command line, by a person or a script. Skip it for a project that builds only libraries, services or graphical programs.

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

- **RS-45** The result goes to stdout, everything else (errors, progress, logs) to stderr; only the binary prints, and a `lib.rs` beside it starts with `#![warn(unreachable_pub, missing_debug_implementations, clippy::print_stdout, clippy::print_stderr, clippy::exit)]`. *(check: clippy, library)*
- **RS-46** File and directory arguments are `PathBuf` or `OsString`, never `String`; show them with `Path::display()`, never with `to_str().unwrap()`. *(check: clippy unwrap_used, second half)*
- **RS-47** Write results with `writeln!` to a locked `stdout()`, flush it and handle the error before exit, and end quietly on `ErrorKind::BrokenPipe`: `println!` panics on a closed pipe. *(test: run the binary into a closed pipe)*
- **RS-48** Return the exit code from `main` as `ExitCode`; `std::process::exit` runs no destructors, so call it only in `main` and never while buffered writers, temp files or guards are alive.
- **RS-49** `main` prints the error with `Display` and its `source()` chain to stderr and returns `ExitCode::FAILURE`; `fn main() -> Result<(), E>` prints it with `Debug`, which suits only a type made for it (`anyhow::Error`). *(test: the error output)*
- **RS-50** Read the command line and the environment once, in `main` or the CLI module, into a typed struct that is passed down; without a parser crate use `args_os`, since `args` panics on a non-Unicode argument.
- **RS-51** `main` only parses the arguments, calls one `run(args) -> Result<…>` in `src/lib.rs` and maps the result to an exit code.
- **RS-52** `(policy)` Exit with 0 on success, 1 on failure and 2 on a usage error, and document it; other codes through `ExitCode::from(u8)`; 101 is a panic and not part of the contract. *(test: run the binary)*
- **RS-53** Test what a user sees by running the built binary (`env!("CARGO_BIN_EXE_<name>")`): exit code, stdout, stderr, files in a temp folder; never the full `--help` text.
- **RS-54** Check `IsTerminal` before blocking on stdin (print the usage instead of waiting) and, per stream, before writing colour or other escape codes. *(test: with piped input)*
- **RS-55** Install a signal handler only when clean-up is needed: it sets a flag or sends on a channel, the work loop checks it, `main` returns normally, and a second Ctrl-C ends the program at once.
- **RS-56** Diagnostics go through `log` or `tracing` to stderr, quiet by default, with the level set by `-v` and `-q` or an environment variable.
