---
paths:
  - "lib/my_app_web/**"
  - "assets/css/**"
  - "assets/js/**"
---
<!-- stacks/elixir/modules/accessibility.md · web code and CSS (opt-in) · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# Accessibility basics

**Use when:** the app has a browser UI that people use with keyboards or assistive technology (any LiveView app that is not an internal prototype). Skip it only when accessibility is explicitly out of scope; it adds ten short rules.

- **A11Y-01** Every input has a label (visible, or `aria-label` when the design has none).
- **A11Y-02** An icon-only button has an `aria-label`.
- **A11Y-03** `phx-click` only on `button` or `a`, never on another tag such as `div`, `span` or `tr` unless it is operable: with `role="button"` together with a non-negative `tabindex` and a key binding (`phx-keydown`, `phx-keyup`; `phx-window-keydown`/`-keyup` need no `tabindex`) on the same tag, or as the wrapper of a native control that has no `phx-click` of its own and so hands its click on: any tag around a `<button>`, a `<label>` around a radio or checkbox. *(check: PhxClickOnlyOnButtonOrLink, ratchet)*
- **A11Y-04** A modal or drawer traps focus (`focus_wrap`, `JS.push_focus`/`JS.pop_focus`), closes on Escape and returns focus to its opener; `phx-remove` does not run on nested nodes, so the focus cleanup runs on every cancel path (LV-35).
- **A11Y-05** The flash region is a live region (`role="alert"` or `aria-live`).
- **A11Y-06** Every pointer-only action (drag, hover menu) and every `phx-keydown` shortcut has a keyboard path.
- **A11Y-07** Remove the focus outline (`outline-none`, `outline: none`) only together with a visible replacement on the same element or its wrapper (`focus-visible:` ring or border, `focus-within:`); with Tailwind v4 prefer `outline-hidden` to `outline-none` when the replacement is a ring, since forced-colours mode drops the ring (a box shadow) but shows `outline-hidden`'s transparent outline. *prevents* keyboard users losing track of focus.
- **A11Y-08** `(policy)` A clickable table row has a real control as its accessible path (a `button`, with `aria-expanded`/`aria-controls` when it expands the row, or a link; one tab stop) and the row click only forwards to it; cell text stays selectable and keyboard activation of the control acts at once. *prevents* a row action reachable only by pointer, and a row that blocks copying its text. *(review: is there a real control, is it the only tab stop, and does the row click do nothing but forward?)*
- **A11Y-09** `(policy)` The handler that forwards a row click to its control forwards a plain primary click only after a short delay (the first click of a double click has `detail === 1`) and cancels the pending forward on a second click (`detail > 1`) or on a new selection within that window; it compares the selection's anchor and focus nodes and offsets with a snapshot taken at `pointerdown`, not the selected text; it ignores a click whose target is itself interactive (link, input, `[contenteditable]`, interactive ARIA role) and leaves modifier and non-primary clicks alone. Known limit: a double click slower than the delay toggles once. The handler is client JS (the module loads on `assets/js/**`). *prevents* a row that toggles when a person selects a word to copy it or double-clicks. *(test: real-browser press/release pairs with click counts and a drag selection leave the row alone, TEST-26)*
- **A11Y-10** `(policy)` A pending row-click forward flushes at once when another row is clicked, and is skipped when its control is no longer connected (removed or replaced by a LiveView patch). *prevents* a forward lost or applied to a stale control after navigating between rows or a re-render. *(test: click row A, then row B within the delay, then both forwards ran in order; remove the control before the delay and nothing throws, TEST-26)*
