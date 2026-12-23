---
title: Publishing state and events
description: Connect to Spark from a game container, publish state snapshots and events, and optionally register field labels.
---

[Enable the integration and restart the game](/Campfire/game-integrations/#use-a-game-integration)
before running these examples inside the game container. See the
[API reference](/Campfire/game-integrations/api/) for response codes, queue
limits and retry rules.

## Connect and register

### Socket discovery

At startup, read `CAMPFIRE_GAME_SOCKET`. If absent, leave the integration inactive
rather than failing the game. Use an HTTP client supporting `AF_UNIX` stream
sockets, or an adapter process in the same container. No Campfire SDK is required.

Use the supplied socket path exactly. After a Spark restart, reconnect to that
path if an existing connection fails. The hostname in `http://spark/v1/publish`
is only an HTTP host value: requests travel through the socket, not DNS or TCP.
Do not send them to the panel's public URL or `/api/v1` endpoints.

You can [publish data](#publish-data) immediately without
[registering labels](#startup-registration-and-labels). Spark can
[queue events](/Campfire/game-integrations/api/#event-queue-and-retention)
even when disconnected from Campfire.

## Publish data

Send `POST /v1/publish` with `Content-Type: application/json` and a version 1
JSON envelope containing exactly one `state` or `event`. The socket determines
the server: do not include a server ID. Do not batch envelopes or send
newline-delimited JSON. Unknown envelope, state, and event properties are rejected;
custom values belong in `state.fields` or `event.data`.

### State snapshots

```json
{
  "version": 1,
  "state": {
    "players": 2,
    "capacity": 20,
    "fields": {
      "game_mode": "survival",
      "player_names": ["Alex", "Sam"]
    }
  }
}
```

Save as `state.json` and publish:

```sh
curl --unix-socket "$CAMPFIRE_GAME_SOCKET" \
  --include --max-time 12 \
  --header 'Content-Type: application/json' \
  --data-binary @state.json http://spark/v1/publish
```

| Property              | Rules                                                 |
| --------------------- | ----------------------------------------------------- |
| `players`, `capacity` | Optional integers from `0` to `1000000`               |
| `fields`              | Optional map of up to 32 scalar or flat-list values   |
| `field_labels`        | Optional inline-label map for unregistered publishers |

A `204` confirms Campfire accepted the snapshot. Without labels, look for
`game_mode` and `player_names` in the server readings.

State is a complete replacement: omitted fields clear previous values, and
`{"version":1,"state":{}}` clears the snapshot. Omit unknown player counts;
use `0` only when the count is known to be zero. Lists do not determine the
built-in player count—publish `players` separately. State has no event ID or
producer timestamp.

To share the running game's version with panel plugins, publish it as a
`fields.game_version` string. This is a convention, not a required property.
Never put credentials in a snapshot.

Publish a complete snapshot periodically, for example every 15 seconds. State
becomes stale after 60 seconds without an update; events do not refresh it. Only the
latest snapshot is stored in memory, with no history, and a panel restart clears
it. While disconnected, keep only the newest unsent snapshot.

Stopped, disconnected, or unknown runtime state suppresses game values. Lifecycle
operations invalidate state and temporarily reject publications until a healthy,
non-busy running observation reopens ingestion. Retry with bounded backoff. Stops
or restarts outside Campfire take effect on the next runtime observation.

### Events

```json
{
  "version": 1,
  "event": {
    "id": "announcement-unique-id",
    "type": "game.announcement",
    "occurred_at": "2026-10-24T00:00:00Z",
    "title": "World update",
    "data": { "world": "Meadows", "message": "The festival has started" }
  }
}
```

Save as `event.json`. Set the ID and timestamp once when the event happens,
not on each request attempt.

```sh
curl --unix-socket "$CAMPFIRE_GAME_SOCKET" \
  --include --max-time 12 \
  --header 'Content-Type: application/json' \
  --data-binary @event.json http://spark/v1/publish
```

A `202` confirms Spark queued the event. Check **Activity → Game events** for
**World update** once Spark delivers it to Campfire.

| Property       | Rules                                                                      |
| -------------- | -------------------------------------------------------------------------- |
| `id`           | Required string, 1–128 bytes; unique within this server's retained history |
| `type`         | Required name following the field-name pattern; namespacing is recommended |
| `occurred_at`  | Required nonzero RFC 3339 timestamp; UTC with `Z` is recommended           |
| `title`        | Required string, 1–256 bytes                                               |
| `data`         | Optional map of up to 32 scalar values; no lists                           |
| `field_labels` | Optional inline-label map for unregistered publishers                      |

Use a fresh ID, such as a UUID, for each distinct event, even after earlier
events expire. Retain the entire envelope unchanged across retries. Campfire
deduplicates per server within retained history; the first stored payload wins.
Reusing a queued ID with different content returns `409`. Different servers
may use the same ID; it is not an authorization token.

Types such as `player.joined`, `game.announcement`, or `valheim.boss_defeated`
are supplied by your integration. Campfire imposes no round or match model and
does not translate event types into game commands.

To attach media, keep the event ID and [upload screenshots or clips](/Campfire/game-integrations/media/)
after Spark accepts the event.

### Field types and limits

| Item                        | Allowed values                                                     |
| --------------------------- | ------------------------------------------------------------------ |
| Field names and event types | `^[a-z][a-z0-9_.-]{0,63}$`                                         |
| Field map                   | At most 32 entries                                                 |
| Scalar                      | String up to 1,024 UTF-8 bytes, finite JSON number, or boolean     |
| State list                  | At most 64 scalar elements; empty and mixed-type lists are allowed |
| Event data                  | Scalars only                                                       |
| JSON envelope               | At most 16 KiB, including whitespace, labels, and list elements    |

Objects, nested lists, and null values—including null list elements—are rejected.
Lengths are byte limits, not character counts. Use strings for opaque IDs or exact
large integers because JSON numbers are decoded as floating-point values. Publish
bounded summaries rather than unbounded collections.

Lists preserve order and duplicates and display as comma-separated values. Blank
strings are omitted from display; an empty or all-blank list displays **None**.
Omit a field when its value is unknown. List state is transient, not a retained
event or offline queue. Users with server-view access can see player names,
as can visitors to a [public status page](/Campfire/status-pages/#what-visitors-can-see)
that lists the server and Discord audiences when those fields appear on a [live server card](/Campfire/discord/#live-server-cards).
[Plugins approved for `servers.game_state`](/Campfire/plugins/#what-approval-grants)
can read both built-in counts and all custom fields, including player lists,
and may retain that data. Publish only information appropriate for these audiences.

## Field display options

### Startup registration and labels

To display `game_mode` as **Game mode** and label event fields, send
`PUT /v1/registration` with `Content-Type: application/json`. You can register
at startup, before publishing any values, or after trying the examples above.
Registration is optional and creates no Activity entry.

```json
{
  "version": 1,
  "registration": {
    "revision": 1,
    "state_fields": { "game_mode": "Game mode" },
    "event_fields": {
      "game.announcement": {
        "world": "World name",
        "message": "Message",
        "mod_version": "Mod version"
      }
    }
  }
}
```

This is the same revision 1 manifest as the [example publisher](/Campfire/game-integrations/#example-publisher).
Use a test server without another publisher's registration. Save the example as
`registration.json` and send it from the game container:

```sh
curl --unix-socket "$CAMPFIRE_GAME_SOCKET" \
  --include --max-time 12 --request PUT \
  --header 'Content-Type: application/json' \
  --data-binary @registration.json \
  http://spark/v1/registration
```

| Property                        | Rules                                                                                          |
| ------------------------------- | ---------------------------------------------------------------------------------------------- |
| `version`                       | Integer `1`                                                                                    |
| `registration.revision`         | Positive, monotonically increasing integer, at most `9007199254740991`                         |
| `registration.state_fields`     | Optional map of state field keys to labels; at most 32 entries                                 |
| `registration.secondary_fields` | Optional set of state field IDs to show only under console details (see below)                 |
| `registration.event_fields`     | Optional map of event types to field-label maps; at most 32 event types and 32 fields per type |

Field keys and event types follow the [field-name rules](#field-types-and-limits).
Labels are nonempty UTF-8 strings of at most 128 bytes, without control characters
or leading/trailing whitespace. They are plain text, not HTML. The envelope must
fit within 16 KiB.

A `204` confirms Campfire stored the definitions. They persist across panel and
Spark restarts until replaced or the server is deleted. Spark does not queue
registrations offline. On `503`, retry with bounded backoff without delaying
event publication.

On `409`, first check that the server still exists, is assigned to this Spark,
and has game integration enabled. A higher revision cannot fix invalid placement.
If placement is correct, check for a stale revision or different definitions at
the same revision. Resend the current manifest unchanged or use a higher revision
for changes. A newer manifest replaces all definitions: omitted definitions are
removed, and an empty manifest is valid.

Registered labels are authoritative; publications need only field keys and values.
Unregistered keys such as `player_names` display exactly as supplied. Labels do
not change filter or card-selection identities. Updated registrations can rename
fields in retained history, but do not rewrite messages already sent to Discord.
Campfire supplies its own labels for built-in `players` and `capacity`.

### Secondary state fields

By default all published state readings are primary. To make **Game mode**
secondary, resend the full [example registration](#startup-registration-and-labels)
with `revision` set to `2` and add `"secondary_fields": ["field.game_mode"]`
inside `registration`.
Use `field.<key>` for custom fields and `players` or `capacity` for built-ins.
IDs must be unique; registration may precede the readings themselves.

To make all fields primary again, send revision `3` without `secondary_fields`.
**Resend `state_fields` and `event_fields` in both revisions** to keep the
labels. Each registration replaces the whole manifest.

The dashboard and server list include only primary readings. Use **Show details**
in **Console** for secondary readings. Keep players and capacity in the same
group to show them together. **Secondary fields are not private**: the monitoring
API still returns them, and the setting does not limit what public status pages
or Discord cards can share.

### Inline-label compatibility

Publishers without registration may send `state.field_labels` or
`event.field_labels`, mapping keys to labels using the same label limits. Each
labeled key must exist in that publication's `fields` or `data`. Registered
servers ignore inline labels in favor of their manifest.

Without registration, state labels must be repeated in each complete snapshot;
omitted labels fall back to the key. Event labels update a persistent dictionary
per server, event type, and field key. An omitted event label preserves the known
label; publishing the key as its label resets its display text. Replaying an
existing event ID does not update labels. Retention cleanup removes unused event
label definitions.

Activity filters retain keys as identity. When multiple event types disagree on
a field label, discovery falls back to the key. Without retained events containing
a field, it disappears from discovery. Prefer registration for new publishers.
