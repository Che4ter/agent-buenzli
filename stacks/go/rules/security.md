---
paths:
  - "/*.go"
  - "**/internal/**/*.go"
  - "**/cmd/**/*.go"
  - "**/pkg/**/*.go"
code: true
---
<!-- stacks/go/rules/security.md · loads on the code paths (root package, internal/, cmd/, pkg/) · the race detector and govulncheck in CI: GOCONC-14, GODEP-08 -->

# Security

- **GOSEC-01** Generate keys, tokens, nonces and session ids with `crypto/rand` (`rand.Text` from Go 1.24, `rand.Read`), never `math/rand` or `math/rand/v2`. *(review: does any secret come from math/rand?)*
- **GOSEC-02** Pass SQL values as query arguments with the driver's placeholders (`?`, `$1`), never formatted into the statement text. *(review: is any SQL string built with `+` or `Sprintf`?)*
- **GOSEC-03** Render HTML with `html/template`; wrap content in `template.HTML` (or the other trusted-content types) only when it comes from a trusted source.
- **GOSEC-04** Run an external program through `os/exec` with an argument list, never through a shell (`sh -c`) with untrusted input.
- **GOSEC-05** Give `exec.Command` the program name alone and each argument separately (`exec.Command("git", "log")`), never one string with spaces. *(check: staticcheck SA1005)*
- **GOSEC-06** When a file name that comes from outside the program must stay below a directory, open it through `os.Root` or `os.OpenInRoot` (Go 1.24); check a name with `filepath.IsLocal` (an absolute path: its `filepath.Rel` to the root) only where no one else can write below the root, since it is lexical and no defence against symlinks; `filepath.Join` with a fixed directory alone does not stop traversal. A program whose purpose is access to arbitrary paths gates that access by a permission check instead and says so in a comment at the call.
- **GOSEC-07** Bound every read of untrusted input (`io.LimitReader`, `http.MaxBytesReader`).
- **GOSEC-08** Keep secrets out of logs: a type that holds a secret implements `slog.LogValuer` and returns a redacted value.
