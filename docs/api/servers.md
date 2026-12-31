---
title: Servers and monitoring API
description: Look up servers, manage their configuration and lifecycle, and consume live and historical readings.
---

Paths are relative to `/api/v1`. Use the `id` from the server inventory wherever a route contains `{id}`. The **scope** column names the permission checked on the target. See [authentication and prerequisites](/Campfire/api/#choose-scopes).

## Inventory and measurements

| Method and path                          | Scope                         | Response or query                                                                                                                                                          |
| ---------------------------------------- | ----------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /servers`                           | `server.view` for each result | Array of visible servers, including `id`, `name`, `spark_id`, `ember_id`, cached `status`, and effective `permissions`.                                                    |
| `GET /servers/summary`                   | `server.view` for each result | Numbered page of `id`, `name`, and cached `status` only; no configuration or permissions.                                                                                  |
| `GET /servers/{id}`                      | `server.view`                 | One server with its configuration, reservations, permission flags, and Ember and Spark information.                                                                        |
| `GET /servers/status`                    | `server.view` for each result | Array of cached runtime status objects keyed by `server_id`.                                                                                                               |
| `GET /servers/{id}/status`               | `server.view`                 | Fresh status from Spark including `state`, `ready`, `busy`, and available operation details.                                                                               |
| `GET /monitoring`                        | Filtered by current grants    | Fleet snapshot with `collected_at`, `sample_interval_seconds`, `servers`, `allocated`, `incomplete`, and Spark readings when authorized.                                   |
| `GET /servers/{id}/metrics`              | `server.view`                 | Latest stored resource usage, including timestamps and available CPU, memory, and disk measurements.                                                                       |
| `GET /servers/{id}/availability/history` | `server.view`                 | Last 24 hours of completed 5-minute buckets: `from`, `to`, `interval` (Unix seconds), and `points` with `online_seconds` and `offline_seconds`. Remaining time is unknown. |
| `GET /servers/{id}/metrics/history`      | `server.view`                 | CPU and memory series. Accepts `from` and `to` in Unix seconds and `limit` in points.                                                                                      |

Use `/servers/summary?page=1&page_size=20` for a compact inventory. Pages start at 1; `page_size` defaults to 20 and accepts 1–100. Results are ordered by creation time, then ID. The response contains `items` and `pagination` (`page`, `page_size`, `total_items`, `total_pages`). Totals count only servers visible to the current credential. A page beyond the last returns an empty `items` array.

CPU and memory history defaults to the last 24 hours and up to 240 points. Request up to 1,000 points across at most 365 days. The result has `from`, `to`, `interval_seconds`, and `samples`. Each sample includes `collected_at`, counts of measurements, and `usage.cpu_percent` and `usage.memory_bytes`, which can be null.

`usage.cpu_percent` measures CPU use with one core equal to 100%. For a chart relative to the server's allocation, use `usage.cpu_allocation_percent` when present. It averages the percentages calculated at each reading, so a change in core count within a bucket does not rescale earlier readings. For older compacted history, Campfire estimates the percentage from the bucket's average limit.

The returned `from` is inclusive and `to` is exclusive. Both are rounded down to five-minute boundaries. History excludes the current, unfinished bucket: a request ending at 10:02 returns data before 10:00, even before compaction. If no bucket is covered, `from` equals `to` and `samples` is empty. Use `/metrics` for the latest reading.

In `GET /monitoring`, each running server's `cpu_limit`, `memory_mb`, and `disk_mb` use the limits reported with the measurement when available. These can differ from the saved configuration in `GET /servers` and the capacity reserved in `allocated`.

In `GET /monitoring`, `servers[].game.secondary_fields` optionally lists state field IDs for console details. Other readings are primary. This hint does not remove any values from `game.state`.

For a bounded fleet summary, use `GET /monitoring?page=1&page_size=20`. `servers` and, when authorized, `sparks` are separate numbered pages of summary rows. The top-level `allocated` total covers all visible reservations, not just this page. Use the unpaged snapshot when you need detailed game fields rather than player counts.

In paged results, `usage.has_container_error`, `usage.has_disk_error`, and `usage.has_disk_quota_error` report whether each diagnostic is present. The error text is not returned. A `null` measurement still means unavailable, not zero.

Both forms of `GET /monitoring` return `sample_fresh_for_seconds` for CPU and memory and `disk_fresh_for_seconds` for disk. A reading is current if it has a sample timestamp, has no corresponding error, and its age (`sample_age_seconds` or `disk_age_seconds`) plus the time elapsed since the snapshot is at most the corresponding window. Use these windows rather than inferring freshness from `sample_interval_seconds`.

Current disk readings include `disk_bytes` and `disk_quota_enforced`.
`disk_accounting` identifies logical file sizes (`logical` or omitted), filesystem
project charges (`project`), Btrfs referenced bytes (`qgroup`), or a Spark total
that combines methods (`mixed`). A disk reading can be available with an
unenforced allocation.

## Configuration and lifecycle

| Method and path                    | Scope                                       | Request and result                                                                                                                   |
| ---------------------------------- | ------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| `POST /servers`                    | `servers.create` and access to target Spark | Send a server configuration, optionally `owner_user_id` or a prepared `backup_token`. Returns `201`, the server, and its `Location`. |
| `GET /servers/{id}/editor`         | `server.configure`                          | Returns Spark and Ember choices, S3 availability, and the proposed Ember configuration when available.                               |
| `PUT /servers/{id}`                | `server.configure`                          | Send the full editable server configuration. Returns the updated server.                                                             |
| `POST /servers/{id}/configuration` | `server.operate`                            | Send `{}` to deliver saved configuration to Spark. Returns a deployment receipt.                                                     |
| `POST /servers/{id}/ember`         | `servers.manage_all`                        | Apply the reviewed server configuration. Returns the updated server.                                                                 |
| `POST /servers/{id}/actions`       | Depends on action below                     | Send an action object. Returns `202` with runtime status.                                                                            |
| `DELETE /servers/{id}`             | `server.delete`                             | Delete the server and its game data. Returns `204`.                                                                                  |

Get available Sparks and Embers from [provisioning](/Campfire/api/administration/#provisioning-and-access).
Send configuration fields at the top level, without read-only properties such as `id` and `permissions`:

- **Server:** `name`, `description`, `spark_id`, `ember_id`, `game_address`, `game_integration`.
- **Game:** `image` and `variables` from the chosen Ember. For `startup_command`, send a name from `startup_choices`, not the command text. Omit it if there are no choices. A single choice is automatic; multiple choices require an explicit selection.
- **Custom startup:** `startup_override` supplies replacement command text. It does not replace the required choice. On `PUT`, include the existing override to keep it; omitting it clears it.
- **Restart policy:** `restart_policy` accepts `unless-stopped`, `on-failure`, or `no`. Omitting it defaults to `unless-stopped` on creation and preserves the current policy on edit.
- **Resources:** `cpu_limit`, `memory_mb`, `disk_mb`, and `ports`. Each port has `bind_ip`, `host_port`, `container_port`, and `protocol`.

When applying an Ember, send the reviewed configuration, including its `ember_id`. To require the **Ember definition** you reviewed, send its JSON `revision` from `GET /embers/{id}` or the server editor in double quotes as `If-Match`. This is not a server revision. An omitted header uses the latest definition. A malformed tag returns `400`; a stale tag returns `412`. Reload the editor and review the new proposal before retrying.

Provisioning and the server editor return only selectable ranges in `port_allocations`, excluding other servers' reservations and pending transfers. The editor includes bindings held by the server being edited. Availability is checked again on save.

On `POST /servers`, callers who also have `sparks.manage` can send `allocate_port_mappings`, a list of zero-based indices into `ports`. For example, `[0]` requests a single-port Spark allocation for the first mapping. The host port must match the container port and protocol declared by the Ember. Allocations and server reservations are saved in one transaction; a failed creation leaves the Spark unchanged. If the selected bind address is no longer offered by the Spark, refresh provisioning and choose again after the `409` conflict. A successful addition records a `spark.ports.allocate` audit event with the Spark, server, actor, and bindings actually added. Already-covered ports do not generate an allocation event. For these callers provisioning also returns `configured_port_allocations` when nonempty, so a reserved port is not mistaken for a missing allocation.

| Value of `action`                             | Required server permission | Additional request fields                                                                                                                                |
| --------------------------------------------- | -------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `install`, `start`, `stop`, `restart`, `kill` | `server.operate`           | Send the action alone, for example `{"action":"start"}`.                                                                                                 |
| `update`, `reinstall`                         | `server.reinstall`         | Native SteamCMD `update` stops a running game and leaves it stopped. Reinstall accepts `mode` of `keep` or `clean`; `clean` removes existing game files. |
| `update_runtime`                              | `server.reinstall`         | Send `{"action":"update_runtime"}`. Pull the deployed image without running the installer. Restart only a running game whose image changed.              |
| `backup`                                      | `server.backups.create`    | `backup_mode` accepts `full` or `savedata`. Save-data backups require an Ember that declares save paths.                                                 |
| `restore`                                     | `server.backups.restore`   | Set `backup` to the archive's `name`. [Stop a running server first](/Campfire/api/guide/#restore-a-backup).                                              |

A runtime status can include `operation_id`, `operation`, `operation_state`, `progress`, and `error`. Use [Start a server and check the result](/Campfire/api/guide/#start-a-server-and-check-the-result) for a working request and polling guidance.

`runtime_update_available: true` means Spark detected a different registry image
for the server’s configured tag. An absent flag is not proof the image is current.

`start`, `restart`, `update`, `reinstall`, and `update_runtime` use the
configuration stored on Spark, even during Ember review. They do not sync
saved changes. If no deployment has been acknowledged or resource limits or
port bindings need syncing, these actions return `409`. Sync the configuration
before retrying.

Use `install` for first installation. `update` and `reinstall` cannot install
a fresh server, even if Spark has its configuration. If maintenance fails or
is interrupted and leaves the server `not_installed`, retry the maintenance
action instead. For `reinstall`, use `mode: "keep"` to preserve existing files.

For [runtime image updates](/Campfire/servers/#update-the-runtime-image), check
that `can_update_runtime` is true and `busy` is false. The server must be
stopped or running with `ready: true`. After syncing a changed image, send
`update_runtime` before restarting so Spark pulls before stopping the game.
Spark selects the image from its deployment. Do not send an image or revision.

Older Sparks lack `server.update_runtime.v1`. On completion, `runtime_update_result`
distinguishes `unchanged` and `updated`. If replacement failed, `rolled_back` or
`rollback_failed` reports the recovery outcome. A failed pull has no replacement
result; check `operation_state` and `error`.

`runtime_recovery_pending: true` means Spark could not finish reconciling the
runtime image. Check Docker and Spark storage, then restart Spark to retry.
Only `stop` and `kill` can supersede pending recovery; either cancels recovery
and keeps the previous image selected.

## Plugin tabs

Use your own browser session with `server.view`. The plugin must be enabled
and assigned to this server. The list and document follow the same contract
as [sidebar pages](/Campfire/api/administration/#plugin-sidebar-pages).
Send `X-Plugin-Revision` for both the document and context.

| Method and path                                               | Result                                                           |
| ------------------------------------------------------------- | ---------------------------------------------------------------- |
| `GET /servers/{id}/plugins/pages`                             | List available server tabs.                                      |
| `GET /servers/{id}/plugins/{pluginID}/pages/{pageID}`         | Tab document as JSON with an `html` field.                       |
| `GET /servers/{id}/plugins/{pluginID}/pages/{pageID}/context` | Approved [server data](/Campfire/plugins/api/#browser-api) only. |

The context route returns `403` without any supported read permission. Opening
a tab does not authorize [manual actions](#manual-plugin-actions).

## Manual plugin actions

Both routes require the caller's own browser session and `server.plugins.run`
on the server. API tokens (including `*`) and **View as** are not accepted.

| Method and path                                            | Request and result                                                |
| ---------------------------------------------------------- | ----------------------------------------------------------------- |
| `GET /servers/{id}/plugins/actions`                        | List enabled plugins with manual actions assigned to this server. |
| `POST /servers/{id}/plugins/{pluginID}/actions/{actionID}` | Send no body. Returns `202` with no body.                         |

Each list entry contains `plugin_id`, `plugin_name`, an opaque `revision` and
`actions` with `id`, `name` and optional `description`. Send the session's
`X-CSRF-Token`. To run only the revision you reviewed, include its quoted
`revision` in `If-Match`. Omitting `If-Match` uses the current installation.
A malformed tag returns `400` and a stale revision returns `412`.
A missing plugin, manual action or server assignment returns `409`
(`plugin.conflict`); reload and review the available actions.
For `409` (`plugin.queue_full`), wait for pending work to finish.
A `202` confirms queueing, not success.

Direct runs share a limit of 10 per caller per plugin in a rolling minute
across all servers and both run endpoints. `429` (`plugin.manual_limit`)
means the caller must wait before submitting another run. Rejected requests
do not count toward the limit.

The permission covers [all manual actions](/Campfire/plugins/#delegate-manual-actions)
on this server. Power requests still require `server.operate` and backup requests
require `server.backups.create`. These routes do not grant access to plugin
settings, schedules, activity or retries.

## Console

| Method and path                     | Scope                  | Request and result                                                                         |
| ----------------------------------- | ---------------------- | ------------------------------------------------------------------------------------------ |
| `GET /servers/{id}/console/history` | `server.console.read`  | List up to 100 recently recorded submissions, newest first.                                |
| `GET /servers/{id}/console`         | `server.console.read`  | Runtime status with recent console output in `logs` when available.                        |
| `GET /servers/{id}/console/stream`  | `server.console.read`  | Long-lived `text/event-stream` with named events and JSON in the SSE `data` field.         |
| `POST /servers/{id}/console`        | `server.console.write` | Send `{"command":"…"}` to a server that supports console commands. Returns runtime status. |

Stream events are `connecting`, `ready`, `output` (`content`), `heartbeat`, `ended`, and `denied`. Heartbeats are sent every five seconds. Stop on `denied`. On an interrupted connection, back off before reconnecting. Read the recent snapshot if needed. The stream does not supply replay IDs. See the [console request and sample event](/Campfire/api/guide/#follow-live-console-output).

### Console snippets

Save a named command to share it with other console writers on this server. Saving a snippet does not run it. The examples start with an empty list. To delete a snippet, replace `{snippet}` with its numeric `id` from the create or list response.

| Method and path                                   | Scope                  | Request body                          | Status | Response body                                  |
| ------------------------------------------------- | ---------------------- | ------------------------------------- | ------ | ---------------------------------------------- |
| `POST /servers/{id}/console/snippets`             | `server.console.write` | `{"name":"Players","command":"list"}` | `201`  | `{"id":1,"name":"Players","command":"list"}`   |
| `GET /servers/{id}/console/snippets`              | `server.console.write` | —                                     | `200`  | `[{"id":1,"name":"Players","command":"list"}]` |
| `DELETE /servers/{id}/console/snippets/{snippet}` | `server.console.write` | —                                     | `200`  | `{}`                                           |

## Events and activity

| Method and path                                       | Scope                                         | Response or query                                                                                                                                 |
| ----------------------------------------------------- | --------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /servers/{id}/events`                            | `server.view`                                 | Page of retained game events. Filter by `type`, `search`, Unix-second `from` and `to`, or `data.<field>`.                                         |
| `GET /servers/{id}/events/filters`                    | `server.view`                                 | Available event `types`, `fields`, and optional `field_labels`.                                                                                   |
| `GET /servers/{id}/events/{event}/media/{attachment}` | `server.view`                                 | Raw media with its recorded content type. Use the numeric event ID and attachment ID. Add `download=1` for attachment disposition.                |
| `GET /servers/{id}/log-alerts`                        | `server.view`                                 | Array of detected alerts. The visible detail depends on console access.                                                                           |
| `POST /servers/{id}/log-alerts/{alert}/dismiss`       | `server.operate`                              | Send `{}` to dismiss an alert. Returns `204`.                                                                                                     |
| `GET /servers/{id}/activity`                          | `server.view`                                 | Page of visible operations, jobs, events, and notifications. Filters include `kind`, `state`, `search`, `type`, `from`, `to`, and `data.<field>`. |
| `GET /servers/{id}/activity/filters`                  | `server.view`                                 | Return filter choices for the supplied `kind`.                                                                                                    |
| `GET /servers/{id}/activity/{entryKey}`               | `server.view`                                 | Read one activity entry and available detail, including job progress where applicable.                                                            |
| `GET /servers/{id}/activity/{entryKey}/notifications` | `server.view`                                 | Page of visible delivery records associated with an entry.                                                                                        |
| `POST /servers/{id}/activity/{entryKey}/retry`        | Eligible delivery and permission to manage it | Send `{}` to retry the selected notification delivery.                                                                                            |

Use the `key` returned by the activity list for `{entryKey}`. Visibility also follows the entry's source, such as schedule, backup, or console permissions. For copies, transfers, and per-server jobs, see the [automation reference](/Campfire/api/automation/#copies-transfers-and-jobs).
