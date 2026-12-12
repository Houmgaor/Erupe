# Multi-instance deployment

Erupe runs as a single process today: one binary owns the sign server, the
entrance server, every channel server, and the HTTP API. This page records what
that means for scaling out, what already accommodates it, and what a second
process would need. It is a design note, not a promise: **nothing here is
implemented yet.**

## Today's constraint

`main.go` builds every channel in-process and then wires the operator API to
them:

```go
registry := channelserver.NewLocalChannelRegistry(channels)
ApiServer.SetGameControl(registry)
```

`LocalChannelRegistry` holds a `[]*Server` and answers live questions —
who is connected, what stage they are in, which channel hosts a given stage —
from those pointers. Both sides of the operator surface depend on that:

- **Reading** (`GET /v2/admin/players`, `/raviente`, `/stream`) returns what
  this process sees.
- **Acting** (`POST .../kick`, `/reload`, `/teleport`, `raviente/start`) reaches
  a `*Session` pointer directly.

So the API can only see and touch its **own** process. Two processes sharing one
database each get their own channel servers and their own registry, and the
operator API of instance A will report zero players while instance B is full. In
practice that makes a multi-process deployment **unoperable** rather than
unsupported: the servers work, the operator just cannot see or steer half of
them.

What does spread across processes already:

| Concern | Where it lives | Shared safely? |
|---------|----------------|:---:|
| Accounts, characters, saves | PostgreSQL | yes |
| Guilds, mail, most content | PostgreSQL | yes (last write wins) |
| Sign sessions / import tokens | PostgreSQL | yes |
| **Live sessions, stages, objects** | process memory | **no** |
| **Raviente siege state** | process memory (`sys_semaphore.go`) | **no** |
| **Chat, worldcast, object sync** | process memory | **no** |
| Rate limiters (save export) | process memory | per process |

The interesting one is the last row's group: whichever process holds a channel's
client connections must also hold its stage map and its Raviente semaphore,
because the packets are relayed between those connections directly.

## What a second process would need

The API already abstracts the live state behind two interfaces, deliberately:

- `channelregistry.ChannelRegistry` (`server/channelserver/channel_registry.go`)
  for cross-channel operations inside the game protocol;
- `gamecontrol.Control` (`server/gamecontrol/gamecontrol.go`), which the API
  consumes, plus the session-action methods in `gamecontrol` added for #53.

A remote deployment needs an implementation of both that can address **the
process owning a given channel**. That means:

1. **Addressing by channel.** A player's `channelPort` is already the natural
   key. The registry would need `owner(channelPort) → process address`, then
   RPC to that address. `kick`, `reload` and `teleport` all start from a
   `charID`, so the character-to-channel map must be global.
2. **A broker.** Redis or NATS publish/subscribe is the usual choice:
   `worldcast`, chat and object sync fan out to every process; per-channel
   actions go point-to-point. Erupe's `Worldcast` signature is already shaped
   for it (it takes the ignored session and channel).
3. **A lease per channel.** If a process dies, its channels must be reassigned
   or their players dropped. The entrance server already lists every channel
   from the `servers` table, so the database is the natural source of truth for
   "which process owns which port"; a lease table with a heartbeat is the
   minimal addition.
4. **A per-twitter view for read endpoints.** `GET /v2/admin/players` would
   have to merge every process's snapshot, or the API becomes a proxy that asks
   each instance in turn. The latter is simpler and keeps the registry honest.

The config surface would then need, per process: which channels it runs
(`Channel.PortRange` or an explicit list), the broker address, and the process's
advertised address for RPC. None of that exists in `config.json` today.

## What is already ready

- The HTTP API never holds channel state itself: `gameControl` is an interface,
  substituted in `main.go` and in tests.
- Session actions in `server/api/session_actions.go` depend on
  `controlWithSessions`, a narrow interface of five methods, not on
  `*LocalChannelRegistry`.
- The Discord admin commands (`server/channelserver/discord_admin.go`) already
  talk to the API **over HTTP** with a scoped key, so they work unchanged once
  the API fronts several processes.
- `erupe-cli` and the SSE stream are HTTP clients too.
- Rate limiters are the only per-process state on the API side that a
  load-balanced deployment would visibly change (a player could get `N ×`
  exports). They are documented as in-memory.

## Why not do it now

The game protocol itself is the hard part, not the API: object sync, chat and
the Raviente semaphore assume one process can reach every `*Session`. Moving
those is a far larger change than the operator surface, and it would need its
own design note. Until then, run **one process per database** and scale
vertically; the API, CLI, Discord commands and metrics all assume that and are
correct under it.
