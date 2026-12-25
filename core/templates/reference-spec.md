> **Status (2026-12-09):** current — draft
Spec review: pending

# Guest reader desk: invited guests reserve books

A worked reference spec for [core/rules/core-spec.md](https://github.com/Che4ter/agent-buenzli/blob/main/core/rules/core-spec.md); the domain is a library's lending desk with a librarian and an invited guest reader. `buenzli spec-check` passes on this file, and a spec of your own follows its shape (spec format 1): copy it, replace the domain, keep the status line, the section, the eight columns and the plan excerpt rules. A spec that touches no screen, route or access has no section: it carries the line `Screens, actors and data flow: not applicable: <reason>` instead, on its own line outside a code fence, never both (for example directly under the title, after the status and review lines; `spec-check` reads it anywhere outside a code fence). A project without a UI (`[spec] ui = false`) writes the section `## Structure and boundaries` of SPEC-10, or its not-applicable line, in place of this one.

## Goal

An invited guest reader sees which books are available and reserves one, without seeing anything a librarian keeps for the desk. The librarian desk screen shows the reservation as it arrives.

## Screens, actors and data flow

| Flow | Screen (new/existing) | Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) | Reference module, difference |
|---|---|---|---|---|---|---|---|
| Librarian lends a book | `LendingWeb.LoanDeskLive` (existing) | `/desk`, staff scope | librarian, `Lending.Access.staff?/1` in `mount` | `Lending.Loans.list_for_desk/1` | `Lending.Loans.lend/2`, loan id | `loans:desk`, `{:loan_changed, id}` | none, this is the reference for the guest screens |
| Guest browses available books | `LendingWeb.GuestReaderLive` (new) | `/guest/books`, guest scope | invited guest, `Lending.Access.guest?/1` in `mount` | `Lending.Loans.for_guest/1` | none, read only | `loans:guest`, `{:loan_changed, id}` | `LendingWeb.LoanDeskLive`: same list component, no lend action, no internal note |
| Guest reserves a book | `LendingWeb.GuestReaderLive` (new) | `/guest/books`, guest scope | invited guest, `Lending.Access.guest?/1` on every event | `Lending.Loans.available/1` | `Lending.Reservations.create/2`, request id | `loans:desk`, `{:reservation_created, id}` | `LendingWeb.LoanDeskLive`: same confirm button, one branch fewer |

## Boundaries

- **Separate screen (SPEC-03).** The guest is a low-trust audience, so the guest reader gets its own screen, `LendingWeb.GuestReaderLive` (new), that reuses the list component of the desk. The desk screen gains no conditional for the guest.
- **Hidden field (SPEC-04).** The loan's `internal_note` is for the desk only. `Lending.Loans.for_guest/1` removes it in the context, and `test/lending/loans_test.exs` asserts that a guest list has no `internal_note` key. No view module filters it.
- **Reused mechanisms (SPEC-05).** Dedupe: `Lending.Reservations.create/2` already keys on the request id. Actor re-check: `Lending.Access.guest?/1`. Row lock: none exists, and none is needed (one insert per request; searched `lib/` for `FOR UPDATE`, nothing found).
- **Broadcast reads (SPEC-06).** The guest screen re-reads `Lending.Loans.for_guest/1` on `{:loan_changed, id}`: one query, bounded by a page of 50 books, allowed by the stack's broadcast-read rule.
- **One shape (SPEC-07).** Reserving uses the confirm button of the desk screen's lend action.

## Appendix: plan excerpt

The plan that follows from this spec; `buenzli spec-check --plan` runs on this file too. A plan carries these lines in its own file. A plan that has no spec writes `**Spec:** none: <reason>` instead, with a non-empty reason, and carries no `Flow:` lines.

**Spec:** `docs/specs/reference-spec.md`

### Task 1: Context function for guests

Flow: Guest browses available books (trace: guest list shows no internal note end to end; query-count: guest list runs one query for any page size)

### Task 2: Guest reservation

Flow: Guest reserves a book (trace: guest reservation end to end with a repeated request id; query-count: none: one insert per request, nothing grows per row)

### Task 3: Desk shows the reservation

Flow: Librarian lends a book (trace: desk lends and shows a new reservation; query-count: desk list runs one query for any number of loans)
