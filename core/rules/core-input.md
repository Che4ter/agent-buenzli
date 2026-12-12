---
paths:
  - "lib/my_app/**"
  - "lib/my_app_web/live/**"
  - "lib/my_app_web/components/**"
  - "test/**"
code: true
---
<!-- core/rules/core-input.md · loads on domain code, forms and their tests -->

# Parsing and validating outside input

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

Outside input is data the product did not write itself: uploaded files, mail, pasted logs, identifiers from other systems, form text. Bounding its size before work is a stack rule (Elixir: SEC-10); the rules below cover what a decoder reports, which specification a validator follows, and how limits and prefilters agree with the code they guard.

- **INPUT-01** A lenient decoder (base64, quoted-printable, a character set, a multipart body) that skips or stops at bad input reports the loss to its caller with the result; a partial result is marked partial, never returned as complete. *prevents* a silently truncated attachment or text that the user takes for the whole. *(test: one bad byte in the middle of the input; the result says partial)*
- **INPUT-02** A validator for an external identifier (an account SID, a container image reference, a domain name, a digest) follows the format's specification, cited next to the validator, and its tests carry the specification's examples and the format's well-known values. *prevents* valid identifiers refused, or invalid ones stored, because the pattern was written from a few samples. *(test: one vector per well-known value and per edge case of the specification)*
- **INPUT-03** Each length limit names one unit (bytes, code points or grapheme clusters), stated once where the limit is defined, and the client and the server enforce it in that unit. HTML `maxlength` counts UTF-16 code units, so it is a client check only when the limit is in that unit; otherwise the client check is the server's validation (a live validate) or a script counting the limit's unit. *prevents* text the form accepts and the server refuses, or the reverse, once it holds multi-byte characters. *(test: a value at the limit made of multi-byte characters passes both sides)*
- **INPUT-04** A coarse prefilter (an SQL `LIKE`, an index lookup) that selects candidates for a stricter matcher is at least as broad as the matcher's normalisation (the same case folding, unescaping of obfuscated notations, whitespace rules). *prevents* matches the matcher would accept but never sees. *(test: one case per notation the matcher accepts, fed through prefilter and matcher)*
