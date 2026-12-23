---
title: Panel API integration guide
description: Read server status, track a start request, restore a backup, follow the live console, and page through audit records.
---

The examples use `campfire.example.org` as the panel host. Use an ID from `GET /api/v1/servers` in place of `example-survival`. See [Make your first request](/Campfire/api/#make-your-first-request) for token setup.

## Read server status

With `server.view`, use `GET /api/v1/servers/status` for a cached fleet snapshot. Each entry's `server_id` corresponds to an `id` in the server inventory. The request does not contact Spark. Missing or expired readings appear as `unknown`, not necessarily offline.

For a fresh reading from Spark, use `GET /api/v1/servers/example-survival/status`. Use this endpoint after an action rather than waiting for the fleet snapshot to refresh. A server is ready for players when its `state` is `running` and `ready` is `true`.

For CPU and memory readings, `GET /api/v1/servers/example-survival/metrics/history?limit=24` returns up to 24 samples for that server. A null measurement indicates a gap in observation. For anonymous visitors, the [public status endpoint](/Campfire/api/publishing/#public-status-pages) exposes only the servers an administrator has published.

## Start a server and check the result

Starting an installed, stopped server requires `server.view` and `server.operate`. Send the following request when the server has no pending copy or transfer.

```http
POST /api/v1/servers/example-survival/actions HTTP/1.1
Host: campfire.example.org
Authorization: Bearer <token>
Content-Type: application/json
Content-Length: 18

{"action":"start"}
```

A `202 Accepted` response acknowledges dispatch, not completion. Poll
`GET /api/v1/servers/example-survival/status` and match the returned `operation_id`.
Wait for `operation_state: "succeeded"` and `busy: false`. A `failed` or
`interrupted` state signals failure. After a start, also check [player readiness](#read-server-status).

If a later operation replaces yours in status, look up the original ID with
`GET /api/v1/servers/{id}/activity/operation%3A{operation_id}`. If you lost the
response and don't have the ID, check [server activity](/Campfire/api/servers/#events-and-activity)
before retrying.

## Restore a backup

Unlike the [browser restore flow](/Campfire/server-backups/#restore-a-backup), the API's `restore` action neither stops nor restarts a running game. Select `server.backups.restore` on the token. Its [prerequisite scopes](/Campfire/api/#choose-scopes) include `server.backups.read`, `server.operate`, and `server.view`.

Restoring while the game is running returns `409 Conflict`. [Check the server's current status](#read-server-status) before retrying.

Choose the archive's `name` from `GET /api/v1/servers/example-survival/backups`. Send each action separately to `POST /api/v1/servers/example-survival/actions`:

1. If the game is running, send `{"action":"stop"}`. Wait for the stop to succeed and `state` to be `stopped`.
2. Send `{"action":"restore","backup":"snapshot.tar.gz"}`, replacing `snapshot.tar.gz` with the chosen `name`. Wait for the restore to succeed and `state` to be `stopped`.
3. To bring the game online, [start it and check the result](#start-a-server-and-check-the-result). Otherwise leave it stopped.

[Check each operation's result](#start-a-server-and-check-the-result) before moving to the next step.

## Follow live console output

The console stream requires `server.view` and `server.console.read`.

```http
GET /api/v1/servers/example-survival/console/stream HTTP/1.1
Host: campfire.example.org
Authorization: Bearer <token>
Accept: text/event-stream
```

The response stays open. Each server-sent event has a name and a JSON `data` field. An `output` event carries a fragment of console text.

```text
event: output
data: {"content":"Server started\n"}

```

If the stream ends, `GET /api/v1/servers/example-survival/console` returns a recent log snapshot. See the [console reference](/Campfire/api/servers/#console) for heartbeat, disconnect, and access-revocation events.

## Read audit history by page

The audit endpoint requires `audit.view` and returns events newest first. This request retrieves up to 100 events whose [target exactly matches](/Campfire/api/automation/#audit) `server:example-survival`. It excludes compound targets such as a particular backup on that server.

```http
GET /api/v1/audit?target=server%3Aexample-survival&page=1&page_size=100 HTTP/1.1
Host: campfire.example.org
Authorization: Bearer <token>
```

The response contains `items` and `pagination`. If `pagination.total_pages` is greater than one, request `page=2` with the same filter and page size. The collection is live, so new events can shift page boundaries between requests. Each event has a stable `id` for recognizing the same record across pages.
