---
paths:
  - "lib/my_app_web/**"
  - "assets/css/**"
---
<!-- stacks/elixir/modules/accessibility.md · web code and CSS (opt-in) · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# Accessibility basics

**Use when:** the app has a browser UI that people use with keyboards or assistive technology (any LiveView app that is not an internal prototype). Skip it only when accessibility is explicitly out of scope; it adds seven short rules.

- **A11Y-01** Every input has a label (visible, or `aria-label` when the design has none).
- **A11Y-02** An icon-only button has an `aria-label`.
- **A11Y-03** `phx-click` only on `button` or `a`; never on `div`, `span` or `tr`. The one accepted operable form of another tag is `role="button"` together with a non-negative `tabindex` and a key binding (`phx-keydown`, `phx-keyup`; `phx-window-keydown`/`-keyup` need no `tabindex`) on the same tag. *(check: PhxClickOnlyOnButtonOrLink, ratchet)*
- **A11Y-04** A modal or drawer traps focus (`focus_wrap`, `JS.push_focus`/`JS.pop_focus`), closes on Escape and returns focus to its opener; `phx-remove` does not run on nested nodes, so the focus cleanup runs on every cancel path (LV-35).
- **A11Y-05** The flash region is a live region (`role="alert"` or `aria-live`).
- **A11Y-06** Every pointer-only action (drag, hover menu) and every `phx-keydown` shortcut has a keyboard path.
- **A11Y-07** Remove the focus outline (`outline-none`, `outline: none`) only together with a visible replacement on the same element or its wrapper (`focus-visible:` ring or border, `focus-within:`); with Tailwind v4 prefer `outline-hidden` to `outline-none` when the replacement is a ring, since forced-colours mode drops the ring (a box shadow) but shows `outline-hidden`'s transparent outline. *prevents* keyboard users losing track of focus. *(planned check: OutlineWithoutFocusStyle)*
