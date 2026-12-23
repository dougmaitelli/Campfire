---
title: Getting started with game integrations
description: Build game mods and adapters that publish state, events, screenshots, and clips through Spark.
---

Game mods, plugins, and adapters publish through a private Spark Unix socket in
the game container. Spark supplies the server identity and forwards publications
to Campfire. Publishers do not need panel API tokens, Spark certificates, or a
public network endpoint.

For dashboards, bots, and scripts that read this data or manage servers over
HTTP, use the [panel API](/Campfire/api/).

Current state appears in server readings; events and media appear in
**Activity → Game events**. [Discord destinations](/Campfire/discord/) can forward
matching events and media and display selected state fields on live cards.

## Use a game integration

A compatible mod handles publishing. You do not need to write a publisher to use one.

1. Install a publisher using its own instructions. The
   [Campfire Valheim plugin](https://github.com/dougmaitelli/campfire-plugin-valheim)
   is one available integration; review its requirements and privacy settings.
2. Open **More server actions → Edit server**, enable **Enable game integration**,
   and save.
3. If **Deployment sync pending** appears, choose **Sync deployment** to send
   the saved settings to Spark.
4. Restart the game through Campfire so its container receives the private socket.
   If the server is stopped, start it instead. See [Restart requirements](/Campfire/servers/#restart-requirements).
5. Check server readings and **Activity → Game events**. Available fields and
   events depend on the mod.
6. Optionally configure a [Discord destination](/Campfire/discord/). Enabling
   publishing alone does not send data to Discord.

If data is missing, check the feature setting, container restart, mod logs, and
Spark connection. Expired or unavailable state does not mean zero players.

## Build a publisher

Start with a test server and enable the integration as described above. Try the
[curl requests](/Campfire/game-integrations/publishing/#publish-data) to send
state and events without registration, or use the [Node.js example](#example-publisher)
to try field labels too.

- **State** describes what is true now, such as the player count. Send a complete snapshot regularly.
- **Events** describe what happened, such as a player joining. Give each event a stable ID for retries.
- **[Screenshots and clips](/Campfire/game-integrations/media/)** attach to a specific event, not a state snapshot.

### Example publisher

The [Node.js publisher](https://github.com/dougmaitelli/Campfire/blob/master/scripts/game-publisher.mjs)
uses built-in modules to register labels and send one state snapshot or event.
Registration is optional, but this example waits for it to succeed, so Spark
must be connected to Campfire. Each invocation sends the same revision 1
definitions as the [registration example](/Campfire/game-integrations/publishing/#startup-registration-and-labels).
Use a fresh test server if you already registered a higher revision or different
definitions. Copy the script into a game container with Node.js:

```sh
node game-publisher.mjs state
node game-publisher.mjs event
```

If registration returns `409`, [check placement and integration settings](/Campfire/game-integrations/publishing/#startup-registration-and-labels)
before changing revisions.

It discovers `CAMPFIRE_GAME_SOCKET`; host-side development can supply the specific
server's socket path as the second argument. It makes one attempt, not a production
retry/outbox implementation. Other runtimes can use the same HTTP contract with
their own Unix-socket-capable clients.

For panel development without a real game, use the
[mock publisher](/Campfire/development/#game-publications-and-alerts). It does not
replace testing against the real Spark socket.

### Publisher lifecycle

Capture state through the game's supported APIs, then hand it to a background
worker. Never perform socket I/O, uploads, sleeps, or retries on the simulation
thread.

1. [Connect to the socket](/Campfire/game-integrations/publishing/#socket-discovery).
2. Send periodic complete [state snapshots](/Campfire/game-integrations/publishing/#state-snapshots),
   keeping only the newest unsent state.
3. Create each [event envelope](/Campfire/game-integrations/publishing/#events) once.
   If loss before Spark accepts it matters, persist it in a bounded producer outbox.
4. Remove the outbox copy after `202`, acknowledging Spark's queue lifetime and
   placement limits.
5. Retain attachment bytes and metadata until `204` or your retry budget expires.
6. Use a short, bounded shutdown flush; never block game shutdown indefinitely.

If you [register labels](/Campfire/game-integrations/publishing/#startup-registration-and-labels)
at startup, do it independently so events can reach Spark's offline queue even
when registration fails.

Rate-limit normal traffic so event bursts do not starve state heartbeats. Media
support is optional; state/event publishers need not implement attachments.

## Test an integration

Use the [publishing requests](/Campfire/game-integrations/publishing/) from inside an opted-in game container with a real Spark,
then verify state and Activity in Campfire. Test at least these cases:

- Clear state with an empty snapshot and omit a previously supplied field.
- Retry an event unchanged and verify one retained entry.
- Disconnect the panel: state should fail transiently while supported events queue.
- Restart Spark with pending events, reconnect to its socket, and verify delivery.
- Stop heartbeats for more than 60 seconds and confirm state becomes unavailable.
- Upload media immediately after `202`, handle a possible `409`, and retry unchanged.
- Shut down during failed publication without blocking the game thread.

For failures, use the [response table](/Campfire/game-integrations/api/#request-limits-and-responses),
`journalctl -u spark`, and Campfire logs. A missing socket usually means the feature
is disabled, the container needs recreation, or Spark is unavailable. Do not add
administrator tokens or Spark private keys to work around placement errors.
