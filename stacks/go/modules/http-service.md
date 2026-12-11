---
paths:
  - "**/*{handler,server,middleware,client}*.go"
  - "**/{http,api,server,web}/**/*.go"
---
<!-- stacks/go/modules/http-service.md · handler, server, middleware and client code (opt-in) · SQL, HTML and bounded reads: go-security.md (GOSEC-02, GOSEC-03, GOSEC-07) -->

# HTTP services and clients

**Use when:** the module serves HTTP or calls HTTP services. Skip it for a module that does neither.

- **GOSEC-09** Serve with an `http.Server` that sets `ReadHeaderTimeout` (and `ReadTimeout`, `WriteTimeout`, `IdleTimeout` as the handlers need); never serve with the bare `http.ListenAndServe`, whose server has no timeouts. *(review: which timeout stops a slow client from holding a connection?)*
- **GOCONC-22** Stop the server with `Server.Shutdown(ctx)`, driven by a signal context, and treat `http.ErrServerClosed` from `ListenAndServe` as a clean exit.
- **GOCONC-23** Send outgoing requests through an `http.Client` that sets `Timeout` (the default client has none), each built with `http.NewRequestWithContext`.
- **GO-52** Close every `Response.Body`, after reading it to the end, so the connection can be reused.
- **GO-53** Write HTTP status codes as the `net/http` constants (`http.StatusNotFound`), not as numbers. *(check: staticcheck ST1013)*
