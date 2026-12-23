---
title: Game integration API reference
description: Look up Spark socket endpoints, queue behavior, retry limits, and panel endpoints for reading game data.
---

## Spark socket endpoints

Publish from inside the game container over the [private Unix socket](/Campfire/game-integrations/publishing/#socket-discovery).
For request bodies, see [state and events](/Campfire/game-integrations/publishing/#publish-data),
[optional label registration](/Campfire/game-integrations/publishing/#startup-registration-and-labels)
and [media uploads](/Campfire/game-integrations/media/).

| Method and path                                   | Request                          | Success                                                                             |
| ------------------------------------------------- | -------------------------------- | ----------------------------------------------------------------------------------- |
| `POST /v1/publish`                                | One state or event JSON envelope | State: `204`, snapshot accepted in memory; event: `202`, persisted in Spark's queue |
| `PUT /v1/registration`                            | Label-registration JSON envelope | `204`: definitions durably stored in Campfire                                       |
| `GET /v1/events/queue`                            | No body                          | `200` with queue-status JSON                                                        |
| `PUT /v1/events/{event_id}/media/{attachment_id}` | Raw bytes and media headers      | `204`: attachment committed in Campfire                                             |

Success responses other than queue status have no body. Errors are plain text;
use HTTP status and `Retry-After`, not error wording, to decide how to recover.

### Host setup and capabilities

Publishing is opt-in per server. After enabling it, choose **Sync deployment**
if [Deployment sync pending](/Campfire/servers/#restart-requirements) appears.
Restart the game through Campfire. This adds a read-only directory mount at
`/run/campfire-game` and sets
`CAMPFIRE_GAME_SOCKET=/run/campfire-game/publish.sock`. The read-only mount permits
socket connections; it does not expose host files or Spark credentials. Disabling
publishing revokes access when Spark receives the configuration. Restart the game
to remove the mount.

Spark recreates listeners after its own restart. Keep its data directory private,
on the host filesystem visible to Docker, and use a short absolute `--data` path:
Linux Unix-socket paths are typically limited to 107 bytes. Host administrators
can access the sockets. Requests are checked against local configuration and
Campfire's authoritative server placement.

The local API version is separate from capabilities negotiated between Spark and
Campfire. A socket connection alone does not guarantee every operation is supported.

`server.game-integration.v2` covers scalar and list-valued state, durable events with commit acknowledgements, media uploads (screenshots and clips), and publisher registration with revision-checked labels and optional secondary field IDs.

Upgrade Spark and Campfire together to negotiate the combined publishing capability. Publishers do not need registration to publish state, events, or media.

## Delivery and error handling

### Request limits and responses

Each server permits 10 JSON publications per one-second window, with at most 32
in-flight publications across Spark. State waits up to eight seconds for panel
acknowledgement. Media has separate upload slots; queue inspection is a separate
GET route.

| Outcome                             | Producer action                                                                                                                                         |
| ----------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Missing socket, reset, or timeout   | Reconnect later. Retry an unchanged event or attachment; send only the newest state snapshot.                                                           |
| `202` event                         | Stop resubmitting; Spark owns its bounded queued copy.                                                                                                  |
| `204` registration, state, or media | The panel operation succeeded.                                                                                                                          |
| `400`                               | Correct schema, metadata, encoding, or content.                                                                                                         |
| `401` media                         | Check Spark's panel authentication; do not add a game API token.                                                                                        |
| `403`                               | Stop publishing and report revoked configuration or server placement.                                                                                   |
| `404` / `405`                       | Check the local `/v1` route and HTTP method.                                                                                                            |
| `409` registration                  | Check server placement and integration settings first. Resend the current manifest unchanged or use a higher revision for changed definitions.          |
| `409` event                         | Restore the original queued payload, or use a new ID for a distinct event.                                                                              |
| `409` media with `Retry-After`      | Wait for the parent event to reach retained history, then retry unchanged.                                                                              |
| `409` media without `Retry-After`   | The attachment ID has different content or metadata; do not overwrite it.                                                                               |
| `413`                               | Correct request size, or media attachment-count/storage limits; do not retry indefinitely.                                                              |
| `429`                               | Apply backpressure and respect `Retry-After`: publication rate limits use one second, full event queues use five seconds. Media slots can also be busy. |
| `503`                               | Retry with bounded backoff; persistent failures need connection, capability, runtime, or Spark-log investigation.                                       |

Log the HTTP status and bounded error text. Use capped exponential backoff with
jitter and a finite retry budget; respect `Retry-After` whenever supplied.

### Event queue and retention

While disconnected, Spark can still queue events. If it is connected to a panel that did not negotiate game publishing, it returns `503` for new events rather than accepting work it cannot deliver on that connection. Already queued events retain their normal retry and expiry rules.

`202` means Spark persisted the event locally, not that Campfire received it.
The queue survives Spark restarts; entries are removed after a committed panel
acknowledgement. Delivery retries use the same event ID.

| Queue property                        | Limit or behavior                                                           |
| ------------------------------------- | --------------------------------------------------------------------------- |
| Capacity                              | 512 events per server; 4,096 per Spark                                      |
| Delivery lifetime                     | 24 hours                                                                    |
| Full queue                            | Rejects new events with `429` and `Retry-After: 5`; existing entries remain |
| Transient delivery failure            | Backoff up to 30 seconds; reconnect triggers an immediate retry             |
| Expired or permanently rejected event | Dropped with a warning in Spark logs                                        |

Deletion or reassignment of a server can permanently reject queued events. Delivery
is not strictly ordered: a delayed retry can arrive after a newer event. Include
a game-specific sequence in `data` if needed. Delivery is neither unlimited nor
an exactly-once guarantee.

Inspect the server's queue:

```sh
curl --unix-socket "$CAMPFIRE_GAME_SOCKET" http://spark/v1/events/queue
```

```json
{
  "pending": 1,
  "limit": 512,
  "node_limit": 4096,
  "dropped": 0,
  "last_error": ""
}
```

Counters and errors are local to the Spark process; pending entries persist.
A corrupt or oversized spool file blocks queue startup rather than silently
removing accepted data. Queue status is aggregate, not an event receipt:
`pending: 0` can mean delivered or dropped. Verify individual events in retained
history.

Campfire retains up to 10,000 events per server for up to 30 days by default,
using panel receipt time rather than the game's clock. Configure these limits in
[Settings reference](/Campfire/configuration/#activity-and-game-event-retention).
Once an event expires, Campfire can record the same ID as a new event and
deliver it to plugins. [Discord delivery history](/Campfire/discord/#delivery-history-retention)
or a retained receipt may still suppress the new message. Server deletion
removes retained game events and attachments.

## Read published data

These are authenticated **panel** API endpoints for readers, not publisher routes.
They require server-view access and applicable token scopes. Mods publishing
through Spark do not need to call them.

### Current state

`GET /api/v1/monitoring` can include a `game` object for each visible server.
`game.updated_at` is the panel's receipt time in Unix seconds. `game.state`
can be absent when the runtime is unavailable, and **old values can still be
present** after the publisher stops sending updates.

Show readings only when `game.state` exists and its age is at least zero but
less than 60 seconds (`now - game.updated_at`, in seconds). Otherwise show
**Unavailable**, not zero players. Use the [unpaged monitoring response](/Campfire/api/servers/#inventory-and-measurements)
for custom fields and `secondary_fields`; paged summaries include only player
counts and capacity in `state`.

### Retained events

`GET /api/v1/servers/{id}/events` uses the shared numbered-page response:

```json
{
  "items": [],
  "pagination": {
    "page": 1,
    "page_size": 50,
    "total_items": 0,
    "total_pages": 0
  }
}
```

Results are ordered by panel receipt ID, newest first. Totals include only matching,
authorized records. Out-of-range pages return an empty `items` array with the
requested page number and current totals. New events or retention deletions can
shift numbered page boundaries; this is not a snapshot. The old `limit` and
`before` parameters are rejected rather than silently ignored.

| Query parameter | Meaning                                                         |
| --------------- | --------------------------------------------------------------- |
| `page_size`     | 1–100; default 20; invalid sizes are rejected                   |
| `page`          | One-based page number; default 1                                |
| `type`          | Exact event type                                                |
| `search`        | Text in title or event data, at most 1,024 bytes                |
| `data.<field>`  | Whole scalar value; empty matches any value for that field      |
| `from`, `to`    | Occurrence time in Unix seconds; inclusive start, exclusive end |

Use `true`/`false` for booleans and numeric text for numbers. Field names follow
publication rules, each name may appear once, and up to 32 field conditions are
allowed. Values are limited to 1,024 bytes. Conditions combine before pagination.
For example, `?search=festival&data.world=Meadows` combines text and field filtering.
The Activity UI's time filters use panel-recorded time, not these occurrence-time
parameters.

Events include producer `event_id`, type, title, occurrence/receipt times, source
server and Spark IDs, scalar data, and attachment metadata.
`GET /api/v1/servers/{id}/events/filters` returns sorted distinct `types` and a
`fields` map of observed scalar values as strings, across the server's retained
history independently of filters or page position.

### Retained media

`GET /api/v1/servers/{id}/events/{event}/media/{attachment}` uses the **panel's
numeric event ID**, not the producer ID used for uploads. Attachment IDs remain
the producer-assigned IDs. The endpoint supports HTTP ranges and `?download=1`.
Responses are private and non-cacheable, not public media links.

## Implementation references

- [Publication schemas and limits](https://github.com/dougmaitelli/Campfire/blob/master/backend/internal/shared/model/game_integration.go)
- [Local HTTP routes](https://github.com/dougmaitelli/Campfire/blob/master/backend/internal/spark/agent/game_integration.go)
- [Event queue](https://github.com/dougmaitelli/Campfire/blob/master/backend/internal/spark/agent/game_event_queue.go)
- [Media schemas](https://github.com/dougmaitelli/Campfire/blob/master/backend/internal/shared/model/game_media.go)
- [Media forwarding](https://github.com/dougmaitelli/Campfire/blob/master/backend/internal/spark/agent/game_media.go)
- [Panel placement and freshness checks](https://github.com/dougmaitelli/Campfire/blob/master/backend/internal/campfire/service/game_integration.go)
