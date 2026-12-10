---
paths:
  - "assets/js/**"
---
<!-- stacks/elixir/rules/assets-js.md · loads on client JS -->

# Client JS and hooks

- **JS-01** A hook cleans up in `destroyed()` everything it started (listeners, timers, observers, third-party instances) and re-reads its element in `updated()` instead of caching DOM state.
- **JS-02** Change DOM that LiveView patches through `this.js()` (for example `this.js().setAttribute(…)`), never by assigning to the element; a patch reverts direct edits. This includes the root of a `phx-update="ignore"` element: LiveView still patches its `data-*` attributes (sets them from the template and removes those the template lacks; other attributes are left alone), so client state in a `data-*` attribute goes on a node the hook creates inside it or through `this.js()`.
- **JS-03** Use the promise form of `pushEvent` (`await this.pushEvent(…)`, with `try`/`catch`); the callback form hides errors.
- **JS-04** `handleEvent` names match the namespaced `push_event` names (LV-30) and include the element's id.
- **JS-05** A `%JS{}` from the server is JSON-encodable: run a prepared command with `this.js().exec(this.el, cmd)` instead of re-implementing it.
- **JS-06** Every hook has a client test in the project's JS test runner.
- **JS-07** A position or range captured from a collaboratively edited document (a selection, a mark range, a popup's anchor) is mapped through every later change, local or remote, before it is used; a UI that cannot map it (a menu, a dialog) closes on any change. *prevents* an edit applied at a stale position after a remote change moved the text. *(review: is every captured position mapped through the changes since capture, or the UI closed?)*
- **JS-08** A client that receives shared document content it cannot represent (an unknown node or mark type, a newer schema) goes read-only and leaves the shared state as it is; it never deletes, resets or rewrites the shared document to fit its own schema. *prevents* one outdated client wiping content for every collaborator. *(test: load a document with an unknown node type; the client is read-only and the shared state is unchanged)*
- **JS-09** A state reducer or an editor plugin's state `apply` function is pure: it returns the new state from the old state and the change, writes no DOM and mutates no object outside the returned state. *prevents* side effects that run again on every replay, undo or concurrent transaction. *(review: does the reducer touch anything but its return value?)*
- **JS-10** Every channel `join` and `push` handles `"ok"`, `"error"` and `"timeout"`, an error tells the user its reason, and no rejection is swallowed by an empty handler (`() => {}`). The server side is WEB-21. *(planned check: EmptyRejectionHandler)*
- **JS-12** A failed `push` is not resent at once in a loop (retry with a growing delay, or stop), and a `join` refused for a reason a retry cannot fix calls `channel.leave()`, since phoenix.js rejoins on its own with backoff after a join error or timeout. *prevents* a client that hammers the server with a request it already refused. *(review: does a refused join leave, and does a push retry back off?)*
- **JS-11** A callback that can fire after its owner was destroyed or replaced (a timer, a reply, an emitter subscription) checks that its owner is still current before it acts (JS-01 for hooks). *(test: destroy, then deliver the late reply; the successor sees nothing)*
- **JS-13** An object's `destroy()` removes every handler and subscription it registered, so a replaced object never emits into its successor. *(test: destroy, then emit on each source it subscribed to; no handler runs)*
- **JS-14** A client handler that depends on event timing, click count (`UIEvent.detail`), focus or the text selection (for example a table row's click-forwarding handler) is proven in a real browser with real input events (TEST-26), not only in a JS unit-test DOM, whose synthetic events reproduce none of these. *(review: does a real-browser test cover each timing or selection assumption?)*
- **JS-15** Every `@source` path in the stylesheet exists, and a static check fails on a missing one. *prevents* classes used only under a moved or renamed directory vanishing from the build without an error: Tailwind skips a missing `@source` path silently. *(check: mix buenzli.css_sources)*
