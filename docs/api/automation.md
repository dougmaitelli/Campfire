---
title: Schedules, jobs, and audit API
description: Schedule server actions, inspect their executions, and track copy and transfer jobs.
---

Paths are relative to `/api/v1`. Schedules describe future work, executions record individual attempts, and jobs track the steps of a server copy or transfer. Keep their IDs separate when polling or retrying.

## Schedules and executions

| Method and path                            | Scope                                                                    | Request and result                                                                                                         |
| ------------------------------------------ | ------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------- |
| `GET /schedules`                           | `server.schedules.read` per server                                       | Array of visible schedules. Optional `server_id` filter.                                                                   |
| `POST /schedules/preview`                  | Authenticated                                                            | Send `cron_expression` and `time_zone`. Returns the next three Unix timestamps as `next_runs` without creating a schedule. |
| `POST /schedules`                          | `server.schedules.manage` and action permission                          | Create a schedule using the fields below. Returns `201` with the saved schedule and its `id`.                              |
| `PUT /schedules/{scheduleID}`              | Same as create                                                           | Send the schedule configuration for the same `server_id`. Returns the updated schedule.                                    |
| `PATCH /schedules/{scheduleID}`            | Same as create                                                           | Send `{"enabled":false}` or `{"enabled":true}`. Returns the updated schedule.                                              |
| `DELETE /schedules/{scheduleID}`           | Same as create                                                           | Remove the schedule. Returns `204`.                                                                                        |
| `POST /schedules/{scheduleID}/run`         | `server.schedules.run` and action permission                             | Trigger an immediate run. Returns `202` with an execution record.                                                          |
| `GET /schedules/executions`                | `server.schedules.read` per server or authorized platform access         | Page of visible executions. Filter by `server_id` or `schedule_id`.                                                        |
| `POST /schedules/executions/{runID}/retry` | Action permission, plus `server.schedules.run` for a scheduled execution | Create another attempt for an eligible failed or interrupted execution. Returns `202` with the new run.                    |

**Run now consumes a one-time schedule**, even before `next_run_at`. Campfire disables the schedule when it records the attempt, so it won't run again automatically at the original time, even if the attempt fails or is skipped. Running a recurring schedule early leaves its next scheduled time unchanged.

`If-Match` is optional for **edit, enable, disable, delete and run now**:

- **Omit it** to use the latest saved definition. For example, an integration can call `POST /schedules/{scheduleID}/run` by ID without fetching the schedule first. This can run an action another user has changed since you last read it.
- **Send it** to require a specific `revision`, for example `If-Match: "3"`. You can reuse the revision returned by a previous list, create or update request. The Campfire UI always sends it. A stale revision returns `412 Precondition Failed`. A malformed header, including an empty value, wildcard or multiple tags, returns `400 Bad Request`.

Both modes check permissions. If the schedule changes between authorization and the operation, the request fails with `412` rather than using an unchecked definition. Review the current schedule before retrying. Saving edits or changing the enabled state advances the revision; advancing a recurring schedule's next run does not.

For example, this `POST /schedules` body creates a **disabled** daily restart. Substitute an actual server ID. To inspect the timing first, send just `cron_expression` and `time_zone` to the preview endpoint.

```json
{
  "server_id": "example-survival",
  "name": "Daily restart",
  "action": "restart",
  "enabled": false,
  "only_when_running": true,
  "cron_expression": "0 4 * * *",
  "time_zone": "UTC"
}
```

Use a five-field cron expression for recurrence, or omit it and supply `next_run_at` in Unix seconds for a one-time execution. Actions are `start`, `stop`, `restart`, `kill`, `backup`, `command`, and [`plugin`](#plugin-actions). A `command` schedule needs the `command` text and `server.console.write`. A backup schedule accepts `backup_mode` (`full` or `savedata`) and `backup_stop_server`. Retention is configured on the server backup policy, not on schedules. Schedules created with a token retain its scopes and recheck account access at dispatch. See [schedule syntax and execution behavior](/Campfire/schedules/).

On backup schedule creation, `initial_backup: true` lets the server wizard retry a lost create response. Repeating the same request returns the original schedule only while its definition is unchanged. A different request or an intervening edit returns `412`; review the schedule instead of retrying the write.

Use the returned run `id` to identify the attempt in execution history. `trigger` is `manual` for **Run now** and explicit retries, or `schedule` for automatic one-time and recurring runs. Inspect `state`, `message`, `started_at`, and `finished_at`. Terminal states include `succeeded`, `failed`, `interrupted`, `cancelled`, and `skipped`.

### Plugin actions

Only an administrator's own browser session can view or manage plugin schedules and their executions. Use `GET /plugins/actions/options?server_id=…` from the [plugin actions API](/Campfire/api/administration/#plugin-actions) and select an action with `schedule` in `triggers`. Use the matching `plugin_digest` and the action's `id` for `plugin_action`. For example:

```json
{
  "server_id": "example-survival",
  "name": "Daily backup digest",
  "action": "plugin",
  "plugin_id": "examples.digest",
  "plugin_action": "report",
  "plugin_digest": "<approved package digest>",
  "cron_expression": "0 8 * * *",
  "time_zone": "UTC",
  "enabled": true
}
```

Omit command, backup and running-state options. An edit cannot convert a server operation into a plugin action or vice versa. Review and save again after changing the package. `plugin_manual: true` means the action supports `/run`. `plugin_unavailable: true` means the approved package is no longer enabled or assigned to this server. Pausing a schedule alone does not block manual runs.

A `running` execution includes time spent waiting for a worker and automatic retries. Match the execution `id` to `action:<id>` in plugin activity. Skipped occurrences were never queued. Retry failed deliveries through plugin activity, not the schedule retry endpoint.

## Copies, transfers, and jobs

| Method and path                 | Access                                     | Request and result                                                                                                                                                                                                                                                       |
| ------------------------------- | ------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GET /servers/{id}/copy`        | `server.configure` and `servers.create`    | Returns a copy template with `server`, `ember`, and backup `policy`.                                                                                                                                                                                                     |
| `POST /servers/{id}/copy`       | Same as template, plus target Spark access | Send the new [server configuration](/Campfire/api/servers/#configuration-and-lifecycle), `copy_files`, and optionally `owner_user_id` and `policy`. Copying files also requires `server.files.read` on the source. Returns `201` with the new server and its `Location`. |
| `POST /servers/{id}/quick-copy` | Same as copying with files                 | Send `{"spark_id":"…"}` to copy with automatically chosen settings. Returns `201` with the new server.                                                                                                                                                                   |
| `POST /servers/{id}/transfers`  | `sparks.manage` and `servers.manage_all`   | Send `target_spark_id` and the target `ports` array. Returns `202` with job progress.                                                                                                                                                                                    |
| `GET /servers/{id}/jobs`        | `server.view` with job-type visibility     | Page of visible jobs involving this server.                                                                                                                                                                                                                              |
| `GET /jobs`                     | Administrator with `*`                     | Page of platform jobs. Optional `type` (`copy`, `transfer`) and `status` filters.                                                                                                                                                                                        |
| `POST /jobs/{jobID}/retry`      | Job has `can_retry` for caller             | Send `{}`. Returns `202` with the updated job.                                                                                                                                                                                                                           |
| `POST /jobs/{jobID}/cancel`     | Job has `can_cancel` for caller            | Send `{}`. Returns `202` with the updated job.                                                                                                                                                                                                                           |

### Track a copy or transfer

Poll `GET /servers/{id}/jobs` and look through the [pages of `items`](/Campfire/api/#http-conventions). There is no `GET /jobs/{id}` endpoint. The token needs `server.view` on the server you query, plus the scopes for the job type:

- **Transfer:** Keep `sparks.manage` and `servers.manage_all` and include `server.view` for polling. Use the original server ID and match the job `id` returned by the `202` response.
- **Copy with files or quick copy:** Use the new server's `id` from the `201` response and find the `copy` job with that `target_server_id`. You can also check the source server's history. Copy history requires `server.configure` on the server you query. A settings-only copy creates no job.

Possible job statuses are `pending`, `running`, `failed`, `cancelling`, `completed`, and `cancelled`. Use `waiting_for_sparks` to distinguish a job waiting on a host from one making progress. Refresh `can_retry` and `can_cancel` before exposing controls because both access and job step affect the available actions. See [copies and transfers](/Campfire/server-transfers/#progress-and-recovery) for recovery behavior.

## Audit

| Method and path | Scope        | Response or query                                                                             |
| --------------- | ------------ | --------------------------------------------------------------------------------------------- |
| `GET /audit`    | `audit.view` | Newest-first page of audit events. Optional `action` and `target` filters match exact values. |

Each event has a stable `id`, `username`, `action`, `target`, `outcome`, HTTP `status`, and Unix-second `created_at`. `api_token_id` identifies the personal token when applicable.

To retrieve one server's records, filter by `target=server:<id>`. Server operations initiated by plugins use this same target and include `plugin_id` and `operation_id` to identify the plugin and the individual operation. See [Read audit history by page](/Campfire/api/guide/#read-audit-history-by-page) for the request and pagination behavior.

Use the same `action` filter for successful and denied attempts. For example, `action=server.update` finds configuration changes and rejected attempts to make them. When an endpoint dispatches several operations, failures before the body can be decoded use the route action (for example, `server.action`); once identified, the operation has its own action (such as `server.restart`). Previously recorded events keep their original action names.
