---
paths:
  - "lib/**"
---
<!-- stacks/elixir/modules/pubsub-ping-reread.md · lib/** (opt-in, alternative to pubsub-payload) -->

# PubSub: ping and re-read

**Use when:** subscribers of a topic have different read permissions (data is scoped per viewer), or receivers must act on current state rather than the state at send time, or a receiver needs more than the change itself to render. The price is one scoped read per subscriber per burst: where subscribers times events per second makes that too costly, coalesce (PUB-06) or narrow the topic instead of putting scoped data into the message. Take exactly one of the two payload modules.

- **PING-01** A broadcast is a ping, `{event, ids}`: atoms, integers and binaries, never a struct or scoped data. The subscriber re-reads the changed rows through the context with its own scope and never trusts data in the message; this re-read is required here, so NoReadInBroadcastHandler stays off for ping topics; a hybrid project (payloads on event topics, pings on row topics) keeps it on with `messages:` naming only the payload messages. *(planned check: struct in a broadcast payload, advisory)*
- **PING-02** The re-read handles `{:error, :not_found}` and `{:error, :forbidden}`: remove the row from the screen, or leave the screen when its subject is gone.
- **PING-03** The cost of one ping is constant: one scoped read of the changed ids, coalesced per burst (PUB-06). *(query-counter test per ping)*
- **PING-04** A context with live views exposes its own `subscribe` functions next to its topic builders; views do not call `Phoenix.PubSub.subscribe/2` with a hand-built topic.
