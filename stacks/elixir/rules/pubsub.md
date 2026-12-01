---
paths:
  - "lib/**"
---
<!-- stacks/elixir/rules/pubsub.md · loads on lib/** -->

# PubSub (both delivery styles)

- **PUB-01** Live data arrives by PubSub, never by polling; a local timer only re-derives display state from the socket.
- **PUB-02** Subscribe once per process and topic; in a LiveView only when `connected?/1`, in `mount/3` (or in `handle_params/3` behind a guard when the topic depends on the URL). A second subscribe delivers every event twice.
- **PUB-03** A topic for scoped data carries the scope id, and a process subscribes only after its scope is authorized to read that scope; a topic built from params without that check is an IDOR.
- **PUB-04** Topic builders and message shapes are defined in one module per area; no topic string literals elsewhere.
- **PUB-05** Broadcast after commit (FP-10), never inside an open transaction. Use `local_broadcast/3` for node-local events (a per-node cache), `broadcast/3` for cluster-wide ones, `broadcast_from/4` when the sender already applied the change.
- **PUB-06** A subscriber coalesces bursts (one re-render per burst, not per message), and the work per message is bounded and does not grow with the number of rows on screen. Whether a handler may read the database follows the project's pubsub module (PAY-04: no read; PING-01: re-read). *(review: does a burst of N messages cause N re-renders or N queries?)*
