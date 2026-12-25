---
paths:
  - "**/*{handler,server,middleware,client}*.go"
  - "**/{http,api,server,web}/**/*.go"
---
<!-- stacks/go/modules/http-service.md · handler, server, middleware and client code (opt-in) · SQL, HTML and bounded reads: go-security.md (GOSEC-02, GOSEC-03, GOSEC-07) -->

# HTTP services and clients

**Use when:** the module serves HTTP or calls HTTP services. Skip it for a module that does neither.

- **GOSEC-09** Serve with an `http.Server` that sets `ReadHeaderTimeout` (and `ReadTimeout`, `WriteTimeout`, `IdleTimeout` as the handlers need); never serve with the bare `http.ListenAndServe`, whose server has no timeouts. *(review: which timeout stops a slow client from holding a connection?)*
- **GOCONC-22** Stop the server with `Server.Shutdown`, driven by a signal context: give it `context.WithoutCancel(ctx)` plus a timeout (GOCONC-04; the signal context is already done), return from `main` only after `Shutdown` has returned, and treat `http.ErrServerClosed` from `ListenAndServe` as a clean exit.
- **GOCONC-23** Send outgoing requests through an `http.Client`, each built with `http.NewRequestWithContext` and bounded: by the client's `Timeout` (the default client has none) or a ctx deadline. `Timeout` includes reading the body, so a long response stream takes a client without it, bounded by its ctx and `Transport.ResponseHeaderTimeout`.
- **GO-52** Close every `Response.Body`; before Go 1.27, when the connection should be reused, read a small rest first, bounded (GOSEC-07).
- **GO-53** Write HTTP status codes as the `net/http` constants (`http.StatusNotFound`), not as numbers. *(check: staticcheck ST1013; by default it leaves out 200, 400, 404 and 500)*
