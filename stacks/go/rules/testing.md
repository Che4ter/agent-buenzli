---
paths:
  - "**/*_test.go"
  - "**/testdata/**"
---
<!-- stacks/go/rules/testing.md · loads on test files and testdata/ at any depth · time in tests: core-time-tests.md -->

# Testing

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

## Failures

- **GOTEST-01** Compare with plain `if` and report with `t.Errorf`; no assertion library and no helper that is one in disguise. *(review: does a failure say what was compared?)*
- **GOTEST-02** Write a failure message that names the function and its input and prints got before want: `t.Errorf("Parse(%q) = %v, want %v", in, got, want)`.
- **GOTEST-03** Report a mismatch with `t.Error` so the test keeps going; use `t.Fatal` only when the test cannot go on (setup failed). Applies to new code; existing calls are not rewritten for it.
- **GOTEST-04** Call `t.Fatal`, `t.FailNow` and `t.SkipNow` only from the test's own goroutine; a goroutine reports with `t.Error` and returns. *(check: go vet testinggoroutine, staticcheck SA2002)*
- **GOTEST-05** Start a test helper with `t.Helper()` and let it fail only for setup problems, not as a hidden assertion.
- **GOTEST-06** Compare whole values (structs, maps, slices) at once, not field by field: in new code with `cmp.Equal`, or `cmp.Diff(want, got)` labelled `(-want +got)` (`github.com/google/go-cmp`); never check equality with `reflect.DeepEqual`. A module that takes no dependency compares with `==` where the type is comparable, else `slices.Equal`, `maps.Equal` or one equality function for the type, and prints got and want whole.
- **GOTEST-07** Check error identity with `errors.Is` or `errors.AsType` (Go 1.26; `errors.As` for a lower `go` line), never by comparing error strings; assert on the message only when the message itself is the contract (text shown to a user).

## Structure

- **GOTEST-08** Run each row of a table-driven test in `t.Run` with a readable name; never identify a row by its index.
- **GOTEST-09** Use `t.TempDir`, `t.Setenv`, `t.Cleanup`, and from Go 1.24 `t.Chdir` and `t.Context`, instead of hand-made equivalents.
- **GOTEST-10** Never call `t.Setenv` or `t.Chdir` in a test or subtest that runs with `t.Parallel` or one with a parallel ancestor; they change the whole process.
- **GOTEST-11** Change no package-level variable in a test; make the seam a field, parameter or option of the code under test. *(review: does this test assign a package variable of the code under test?)*
- **GOTEST-12** Put test doubles in a `<pkg>test` package, and export nothing only for tests (an `export_test.go` in the package gives tests access); a seam that other packages' tests need is an option of the constructor or lives in the `<pkg>test` package, never an exported package variable.
- **GOTEST-13** Scope setup to the tests that need it; use `TestMain` or `sync.Once` only for expensive setup that many tests share.
- **GOTEST-14** Test an HTTP client against a real server from `net/http/httptest`, not a hand-written mock of the client; from Go 1.27 `httptest.NewTestServer(t, h)` serves it on an in-memory network (send through `server.Client()`), which also works in a `testing/synctest` bubble.
- **GOTEST-15** Give test, benchmark, fuzz and example functions well-formed names and signatures (`TestXxx(t *testing.T)`, `ExampleType_Method`). *(check: go vet tests)*

## Fuzzing, time and benchmarks

- **GOTEST-16** Give a parser or decoder of untrusted input a fuzz test (`FuzzXxx` with seeds from `f.Add`) that is fast, deterministic and free of global state.
- **GOTEST-17** Test time-dependent concurrent code inside a `testing/synctest` bubble (`synctest.Test`, Go 1.25) or against an injected fake clock, not with real sleeps; a test that waits on a real child process or the OS cannot run in a bubble.
- **GOTEST-20** A test that wants a deadline in the past takes one that has passed (`context.WithDeadline` with an old time), never one a nanosecond ahead. *prevents* a test that passes until a coarse clock has not ticked yet.
- **GOTEST-18** Write new benchmarks with `for b.Loop() { … }` in a module with `go 1.24` or later.
