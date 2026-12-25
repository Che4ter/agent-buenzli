---
paths:
  - "lib/**"
---
<!-- stacks/elixir/modules/pubsub-payload.md · lib/** (opt-in, alternative to pubsub-ping-reread) -->

# PubSub: the payload carries the change

**Use when:** every subscriber of a topic has the same read permission (one audience per topic), many subscribers times many events per second would make a database read per subscriber per event too costly, receivers can work from the state at send time (a version number lets them drop stale messages and reload on a gap), and a receiver needs more than the change itself only rarely, because the message carries just the changed fields. Take exactly one of the two payload modules.

- **PAY-01** A topic's audience is its authorization unit: the payload holds only what every subscriber of that topic may see; data for a narrower audience goes on a narrower topic.
- **PAY-02** The payload is small and derived: ids, versions and the changed fields; never a struct with associations, secrets or a whole list.
- **PAY-03** Full state is loaded in `mount/3`/`handle_params/3`; a handler applies the delta with bounded work. A version or sequence number in the payload lets it drop stale or out-of-order messages; on a gap it reloads once.
- **PAY-04** A broadcast handler does no database read: it applies the payload, and reloads only on a version gap (PAY-03). In the ping-reread module the re-read is required instead (PING-01). *(check: NoReadInBroadcastHandler, advisory; review: follow each call from the handler into the project's other modules)*
