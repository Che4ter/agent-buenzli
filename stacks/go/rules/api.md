---
paths:
  - "/*.go"
  - "**/internal/**/*.go"
  - "**/cmd/**/*.go"
  - "**/pkg/**/*.go"
  - "**/doc.go"
code: true
---
<!-- stacks/go/rules/api.md · loads on the code paths (root package, internal/, cmd/, pkg/) and every doc.go · names every file needs: go-code.md -->

# API, doc comments and performance

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

## Names and shapes

- **GO-17** Leave the package name out of exported names: `bufio.Reader`, not `bufio.BufReader`; `widget.New`, not `widget.NewWidget` when the package has one main type. Applies to new names; an existing one is renamed only with a deprecation path.
- **GO-18** Name a getter for its field (`Owner()`), never `GetOwner()`; a setter is `SetOwner`; a lookup by key or an RPC method is not a getter. Applies to new names; an existing one is renamed only with a deprecation path.
- **GO-19** Give all methods of a type the same receiver name. *(planned check: staticcheck ST1016 via staticcheck.conf)*
- **GO-20** Make a type's methods all pointer receivers or all value receivers; when in doubt, use pointer receivers.
- **GO-21** Declare an interface in the package that calls it, with only the methods that package calls, and only once a second implementation or a test needs it; return concrete types. Only to break an import cycle may it live in one small contract package that many consumers import, and a constructor that registers into that package may return the interface. *(review: does more than one type satisfy this interface today, or does it sit in a contract package that breaks a named import cycle?)*
- **GO-22** Use a type parameter only where the same code would otherwise be written for several types; when the code only calls methods, take an interface.
- **GO-23** `(policy)` Decode structured input of a known shape into typed structs, not into `map[string]any` read through hand-written type assertions, unless a documented contract needs the map.
- **GO-24** Return a nil slice for "empty", unless an encoding must show `[]` (JSON encodes nil as `null`), and never make callers tell nil from empty; test with `len(s) == 0`.
- **GO-25** Name results only to document them or so a deferred function can set them; use a naked `return` (no values, returning the named results) only in a function of a few lines.
- **GO-26** Give a function with many parameters an options struct; use variadic options only when the flexibility pays for the extra code.
- **GO-27** Split a file that grows to thousands of lines along cohesive lines into several files of the package.
- **GO-28** Import packages by name, never with a dot import. *(check: staticcheck ST1001)*
- **GO-29** Write a struct literal of another package's type with field names (`pkg.Opts{Limit: 5}`). *(check: go vet composites)*

## Doc comments

- **GO-30** Give every exported top-level name a doc comment. Applies to new exported names and to an existing one whose signature or behaviour changes; the rest are not swept for it. *(review: no checker reports a missing doc comment; is every new exported name documented?)*
- **GO-31** Start a doc comment with the name it documents, as a full sentence (`// Parse reads …`, `// A Client sends …`). *(planned check: staticcheck ST1020, ST1021, ST1022 via staticcheck.conf)*
- **GO-32** Write one package comment for a library package, `// Package token …`, directly above the `package` clause in one file of the package; any header comment (a licence block, a `// Code generated … DO NOT EDIT.` marker) needs a blank line before `package`, else it becomes the package comment; in a package with generated files, put the package comment in `doc.go`. *(planned check: staticcheck ST1000 via staticcheck.conf; a header comment glued to `package` needs review)*
- **GO-59** Start the package comment of a command with the program name (`// Gofmt formats Go programs.`). *(review: ST1000 skips package main; does the command's comment name the program?)*
- **GO-33** Document what callers need: results, side effects, special cases, the zero value, whether concurrent use is safe, cleanup the caller owes, context behaviour, and the sentinel errors or error types returned.
- **GO-34** Keep implementation details and history out of doc comments: no account of how it works inside, what it replaced or why it changed. A compatibility promise callers rely on (output kept byte-identical with an earlier release) is a contract, not history: state it.
- **GO-35** `(policy)` Write comments a reader can follow from the code alone: no private ticket ids, no references to a predecessor implementation.
- **GO-36** Document a function that returns a bool with "reports whether …".
- **GO-37** Mark deprecated API with a paragraph `Deprecated: use X instead.` in its doc comment.
- **GO-38** Call no deprecated API in new code; move to the replacement its doc comment names. *(check: staticcheck SA1019)*

## Performance

- **GO-39** Build a string piece by piece with `strings.Builder`; use `+` for a few parts and `fmt.Sprintf` to format.
- **GO-40** Pass values, not pointers, when the only gain would be a few saved bytes.
- **GO-41** Compile a regular expression once, at package level (`var re = regexp.MustCompile(…)`); never call `regexp.MatchString` (or `Match`) with a constant pattern in a loop. *(check: staticcheck SA6000)*
- **GO-42** Store pointers in a `sync.Pool`, not values. *(check: staticcheck SA6002)*
