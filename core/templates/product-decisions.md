> **Status (2026-12-09):** current — docs format 1, template. In the copy, delete this line; the next line becomes the status line.

> **Status (YYYY-MM-DD):** current — binding product decisions, grouped by area. Append with the next number; never renumber.

# Product decisions

Visible product behaviour: screens, wording, defaults, who may do what.
Mechanisms go to `docs/decisions/` (ADRs). A mixed decision lives here when
its visible behaviour is primary; the ADR that implements it names the entry.

**Weight**: *considered* = decided one by one, binding. *weak* = accepted in
bulk ("all as recommended"), revisitable without ceremony. The tag is
optional: an entry is considered unless it, or its batch, is marked weak.

Entry format (heading form):

```text
### D<n> — <title> (<YYYY-MM-DD>, <source: spec path, owner ruling>)  [weak]
<1–3 lines: what the product does, and why if not obvious.>
<optional: superseded by D<m>>
```

The list form is equivalent: `- **D<n>.** <text> (<YYYY-MM-DD>, <source>)`.

## <Area 1, e.g. sign-in>

<!-- numbering starts at one: D<n> with n = 1 -->

## <Area 2, e.g. lists and search>

## <Area 3, e.g. settings>
