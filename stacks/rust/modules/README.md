# modules

Opt-in rule files. A project lists the modules it takes and copies those into `.claude/rules/` like the stack's `rules/` files, renamed to `rust-<file>.md` (procedure: [../rules/README.md](../rules/README.md)). Each file opens with a **Use when** paragraph: read it to decide. The `clippy.toml` entries that a module's rules ask for are in [../README.md](../README.md#bans-per-module).

| File | Loads on (`paths:`) | Ids | Take when |
|---|---|---|---|
| `library.md` | `**/src/**/*.rs`, `**/Cargo.toml` | `RS-27`–`RS-44` | a crate is a library that other code builds on |
| `cli.md` | `**/src/main.rs`, `**/src/bin/**/*.rs`, `**/src/cli.rs`, `**/src/cli/**/*.rs` | `RS-45`–`RS-56` | the project ships a command-line program |
| `async.md` | `**/src/**/*.rs` | `RSASYNC-01`–`RSASYNC-18` | the project has async code |
| `http-client.md` | `**/src/**/*{client,http,api,fetch,download}*.rs`, `**/src/**/{client,http,api}/**/*.rs` | `RS-57`–`RS-65` | the project calls HTTP services or downloads over HTTP |
| `desktop.md` | source files named for self-update, credentials, autostart, the single instance or paths (the list is in the file) | `RS-69`–`RS-83` | people install the program on their own computer, and it updates itself, keeps a login, starts with the session or runs once |
| `gui-iced.md` | source files named after the parts of a user interface (`app`, `ui`, `view`, `screen`, `page`, `widget`; the list is in the file) and `main.rs` | `ICED-01`–`ICED-11` | the project draws its windows with iced |

The globs of `http-client.md`, `desktop.md` and `gui-iced.md` go by file name. For such code in a file with another name, list the paths under `[overrides."rust-<file>.md"]` in `buenzli.toml`; the list replaces the globs.

No module yet for services, `unsafe` with FFI, user interfaces other than iced, performance or procedural macros.
