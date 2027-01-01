---
paths:
  - "lib/my_app_web/**"
---
<!-- stacks/elixir/rules/security-web.md · loads on web code · Paths use `my_app` as a placeholder; rewrite it to the app name when copying (see `stacks/elixir/rules/README.md`). -->

# Security: web layer

## Authorization in LiveView and controllers

- **WEB-01** Three checkpoints: page access is the `live_session`'s `on_mount` (not repeated in `mount/3`); resource access in `handle_params/3`; action access in every `handle_event/3`, LiveComponents included, through a scoped context call (SEC-01, SEC-02). Any client can send any event with any params. *(test: one foreign-scope test per screen)*
- **WEB-02** Each `live_session` has an `on_mount` list that matches its router pipeline; every live route sits in a `live_session`; a new access tier is a new `live_session`, not a flag. *(router test: every live route's session has the auth hook, allow-list for public pages)*
- **WEB-03** A long-lived view or channel re-checks the actor before sensitive writes and reacts to an access-changed broadcast by re-authorizing, leaving, or pushing the new rights to its client (write access to read-only and back); the client never has to infer its rights from refused writes. *(test: revoke write access while the view is open; the client shows read-only without a refused write)*
- **WEB-04** Never change state on `GET`; never route one action for both GET and POST.
- **WEB-05** A controller action calls the context with the scope, returns 404 for forbidden and not found alike and guards its params (`is_binary`, known keys); a request whose params match no clause is a 400 (`Phoenix.ActionClauseError`), so no hand-written fallback clause is needed.
- **WEB-06** A channel authorizes in `join/3` per topic and validates every `handle_in/3` payload.
- **WEB-19** A client-sent id that names a per-session resource (an upload staged outside `allow_upload/3`, a draft, a pending job) is looked up in the set this socket or session created, and an unknown id is refused before it is used. *prevents* one session cancelling or claiming another session's resource by sending its id. *(test: send an id another session created; nothing changes)*
- **WEB-21** A channel that refuses a join or a pushed request replies with an error and a reason the client can show (`{:error, %{reason: r}}` from `join/3`, `{:reply, {:error, %{reason: r}}, socket}` from `handle_in/3`), never `{:noreply, socket}` to a push that waits for a reply. *prevents* a client that waits for its timeout and retries a request the server already refused; the client side is JS-10. *(test: refuse a join and a push; the client receives the reason)*

## Sessions and sockets

- **WEB-07** Keep `protect_from_forgery` in every pipeline that fetches the session; at sign-in delete the CSRF token and renew the session.
- **WEB-17** `<.form action={…}>` with any method but `get` already renders the `_csrf_token` hidden input; never add one by hand. *prevents* a duplicate token field. *(review: does a form with `action` carry a hand-written `_csrf_token` input?)*
- **WEB-08** Leave `check_origin` at its default outside dev; a socket with `connect_info: [session: …]` refuses `connect/3` without a valid session.
- **WEB-09** Set `:live_socket_id` at sign-in and broadcast `"disconnect"` on it at sign-out, user deletion and token revocation.
- **WEB-18** An unauthenticated form that looks up an identity (a sign-in link, a password reset) answers known and unknown identities with the same response through the same code path and sends the mail after the response (a supervised task or a job). Phoenix 1.8's `phx.gen.auth` delivers the mail inside the request for known addresses only; meeting this rule is a departure from generated code (AUTHGEN-02). *prevents* account enumeration by timing. *(review: does the request for an unknown address return measurably sooner than for a known one?)*

## Responses

- **WEB-10** Never set the response content type from a stored or client value. Serve stored files through one download helper that sends `content-disposition: attachment`, `x-content-type-options: nosniff`, a `default-src 'none'; sandbox` CSP and `cache-control: no-store`, with a server-detected type or `application/octet-stream`. *(check: ForbiddenCall on `send_file`/`send_download` outside the helper)*
- **WEB-11** No user data in a response header without validation; build `content-disposition` filenames with RFC 6266 / RFC 8187 quoting.
- **WEB-12** A LiveView crash report must not print the last event's secret params. Phoenix's `Inspect` for `Phoenix.Socket.Message` (1.8) filters payload map keys that contain a `:filter_parameters` name and string values that contain `<name>=`, but a form event's `value` is one URL-encoded string, so a nested field (`user[password]`, sent as `user%5Bpassword%5D=`) is not filtered. List every secret field name (CFG-06) and its URL-encoded form in a form event value (`"password%5D"` next to `"password"`; `Inspect` then prints the whole value as `[FILTERED]`), or add a Logger filter on socket messages. A `handle_event/3` wrapper does not help: the crash report prints the raw message the channel received before any callback. A payload kept outside that struct (an assign, a hook's own message, a log line) needs its own filter (FP-15). *(test: crash on a form event whose nested field carries a secret, refute it in the captured log)*
- **WEB-22** No inline `style` attributes in templates or components: a strict CSP (`style-src` without `'unsafe-inline'`) drops them. Two fixes work under it: a finite set of classes, or a JS hook that sets the style through the CSSOM (`el.style.width = ...` or `el.style.cssText = ...`; `setAttribute("style", ...)` is blocked like the attribute). A deliberate site takes `<%!-- inline-style-ok: <reason> --%>`. *(check: NoInlineStyle)*
- **WEB-23** `(policy)` An id from params, `phx-value-*` or an event payload is parsed by the project's one bounded helper: `Integer.parse/1` alone accepts values beyond the database's bigint range, and the query raises (a 500). *(check: UnboundedIdParse, advisory; `# id-parse-ok: <reason>`)*
- **WEB-13** Error pages and flashes never show `Exception.message/1` or `inspect/1` of internal errors.

## Uploads and limits

- **WEB-14** Every `allow_upload/3` declares `accept:`, `max_entries:` and `max_file_size:`; `accept: :any` carries `# upload-any-ok: <reason>`. *(check: UploadWithoutLimits)*
- **WEB-15** Never trust `entry.client_type` or `client_name`: detect the type server-side, store under a server key, show the client name only sanitised. *(check: ForbiddenCall on `.client_type` outside the validator)*
- **WEB-16** Rate-limit sign-in and other expensive actions on the server; `phx-debounce` is UX, not a limit.
- **WEB-20** An event names a row by its key (its id, or one the server gave a row that is not saved yet), never by its position, and the server finds the row by that key and ignores an unknown one. LiveView holds back only a second click on the same element: after one click removed a row, a quick click on another row still sends its old position, which now names a different row, and a range check does not see it. A position is fine in a list that never changes, in a list that the same event brings (a form that sends all its rows, as `inputs_for` with `sort_param` and `drop_param` does), or beside the version of the list, which the server compares first (a drag). Then it is parsed with `Integer.parse/1` (the whole string, no remainder) or accepted as an `is_integer/1` value (a hook's `pushEvent` sends JSON numbers), checked `0 <= i < length(list)`, and refused when it is missing or fails that, by one function of the web layer: `Enum.at/2`, `List.replace_at/3` and `List.delete_at/2` count a negative index from the end. *prevents* a quick second click that removes the wrong row, and a forged index that edits the last item. *(check: IndexFromParams)*
