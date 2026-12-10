> **Status (2026-12-09):** current — docs format 1, template. In the copy, delete this line (the next line becomes the status line) and set the date to the day the rows were last checked.

> **Status (YYYY-MM-DD):** current — mechanism register, docs format 1.

# Mechanism register

One file per project, kept where the spec author finds it (for example `docs/mechanisms.md`). For each job a change needs again and again, the module that already does it, so a spec names it in `Reference module, difference` instead of writing a second copy (SPEC-05). A job with no row is searched for and the search is recorded in the spec.

| Job | Reference module | Why this one | Last checked |
|---|---|---|---|
| Dedupe a write that may be repeated | `<Lending.RequestLog>` | already keys writes by client request id | `<YYYY-MM-DD>` |
| Re-check the actor before a write | `<Lending.Access>` | one place that knows desk and guest roles | `<YYYY-MM-DD>` |
| Lock a row for a read-modify-write | `<Lending.Loans.lock/1>` | used by every loan change | `<YYYY-MM-DD>` |
| Store an upload | `<Lending.Uploads>` | size and type bounds in one place | `<YYYY-MM-DD>` |
| Build a URL or token for an invited guest | `<Lending.GuestLinks>` | signs and expires links | `<YYYY-MM-DD>` |
| Show an outage state | `<Lending.Outage>` | one banner and one retry text | `<YYYY-MM-DD>` |

Update "Last checked" when the module is confirmed to still do the job; replace a row when the module is retired.
