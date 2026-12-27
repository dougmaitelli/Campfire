---
title: Administration and accounts API
description: Provision servers, administer Sparks and Embers, grant access, and identify browser-only account routes.
---

Paths are relative to `/api/v1`. Platform scopes narrow the token owner's existing rights. A tool that creates servers can use provisioning options without needing access to global Spark or Ember administration.

## Appearance

| Method and path      | Access | Result                                                                                        |
| -------------------- | ------ | --------------------------------------------------------------------------------------------- |
| `GET /public/themes` | Public | Array of installed manifests (`file`, `name`, `version`, `base`, `tokens`) in filename order. |

Entries retain the version 1 shape. `tokens` includes validated, normalized appearance properties, not the raw optional `appearance` object from disk. An empty installation returns `[]`; built-in themes ship with the panel and are not listed. See [theme development](/Campfire/theme-development/) for the file format.

## Panel updates

| Method and path            | Access                 | Result                                                                                                           |
| -------------------------- | ---------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `GET /panel/update-status` | Administrator with `*` | `{"available_version":"v1.2.3"}` when a newer stable Campfire release is known; otherwise `{}`. No installation. |

This endpoint reads the [last panel update check](/Campfire/operations/#panel-update-notices) without contacting GitHub. It returns `{}` before the first result, on development builds and after a failed check.

| Method and path         | Access                        | Result                                |
| ----------------------- | ----------------------------- | ------------------------------------- |
| `POST /panel/changelog` | Administrator browser session | Reserve or renew the popup.           |
| `PUT /panel/changelog`  | Administrator browser session | Acknowledge dismissal. Returns `204`. |

Both requests take `{"version":"v1.2.3","tab":"a1b2c3d4"}`. Use the running
version from the session and a random ID unique to the tab (up to 64 lowercase
hexadecimal characters or hyphens). Keep the ID across reloads.

Only the [first active administrator](/Campfire/operations/#panel-update-notices)
can reserve the popup. `POST` returns `200` with `version`, `refresh_after`
in seconds and optional `sections` with a plain-text `title` and `changes`
array. Repeat after `refresh_after` while the dialog is open. The reservation
expires after two minutes without renewal. Other tabs, other administrators,
acknowledged releases and mismatched versions receive `204`.

Send `PUT` only on explicit dismissal. Only the current reservation holder can
acknowledge the release across all sessions. Stale or repeated acknowledgments
have no effect. API tokens and **View as** cannot use either method.

## Provisioning and access

| Method and path                                | Access                          | Request and result                                                                                                                                                                      |
| ---------------------------------------------- | ------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /permissions`                             | Authenticated                   | Array of server permission definitions with `id`, `group`, `label`, and `requires`. For the caller's effective grants on a particular server, read that server's `permissions` instead. |
| `GET /provisioning`                            | `servers.create`                | Default response: `sparks`, `embers`, and `s3_available` for the server creation form.                                                                                                  |
| `GET /provisioning/access`                     | `servers.create`                | Returns assignable server `roles`, `subject_users` and `subject_roles` for sharing a new server.                                                                                        |
| `GET /servers/{id}/access`                     | Owner or administrator with `*` | Current `owner`, `members`, `grants`, assignable `roles`, and possible subjects.                                                                                                        |
| `POST /servers/{id}/access/grants`             | Owner or administrator with `*` | Send `access_role_id` and exactly one subject, `username` or numeric platform `role_id`. Returns `204`.                                                                                 |
| `PUT /servers/{id}/access/grants/{grantID}`    | Owner or administrator with `*` | Update the grant's `access_role_id`. Returns `204`.                                                                                                                                     |
| `DELETE /servers/{id}/access/grants/{grantID}` | Owner or administrator with `*` | Remove the grant by its `id`. Returns `204`.                                                                                                                                            |
| `POST /servers/{id}/members`                   | Owner or administrator with `*` | Assign one user by `username` and server `role_id`.                                                                                                                                     |
| `DELETE /servers/{id}/members/{userID}`        | Owner or administrator with `*` | Remove an individual's membership.                                                                                                                                                      |
| `PUT /servers/{id}/owner`                      | `servers.manage_all`            | Send `{"user_id":123}` to reassign ownership. Returns the updated access details.                                                                                                       |

`GET /provisioning` returns one of three response shapes:

- **Creation form:** With no query parameters, `sparks` and `embers` are arrays of available options. Only this response includes `s3_available`. Ember definitions omit hidden variable defaults.
- **Catalog:** Supply `page` or `page_size` without IDs, for example `GET /provisioning?page=1&page_size=20`. `sparks` and `embers` are separate numbered pages of `{id, name}` entries.
- **Selection:** Supply `spark_id`, `ember_id`, or both, with or without pagination. The response contains only the requested `spark` and/or `ember` objects. `page` and `page_size` apply only to `spark.port_allocations`, a page of free port ranges.

The selected `ember` lists `images`, `required_ports`, `startup_choices` and visible, editable `variables`. A variable's `can_omit` indicates that its default satisfies the declared constraints. This response omits default values and startup command bodies.

For example, to grant a user a server role, look up the role in the server's `/access` response. If its ID is `7`, send `{"username":"alex","access_role_id":7}` to `/access/grants`. When assigning the same server role to a group, replace `username` with the group's numeric `role_id`. See [accounts and access](/Campfire/authentication/) for how the resulting grants combine.

For servers and Sparks, POST creates a grant and returns `204` with its numeric ID in the `Campfire-Grant-ID` response header. If the subject already has a grant, POST returns `409` without changing it.

Use the grant's `id` from `/access` or the creation response to update or remove it. PUT accepts only the new level, for example `{"access_role_id":7}`. It cannot change the subject or create a missing grant (`404`). DELETE returns `204` even if the grant is already absent.

By default, PUT and DELETE apply regardless of the current access level. To act only if the level still matches the one you reviewed, send the previous `access_role_id` as a quoted `If-Match` header, for example `If-Match: "5"`. A changed or missing grant returns `412` without applying the request.

## Sparks

All routes in this group require `sparks.manage`. A Spark represents one game host. Its configuration includes `name`, `description`, `disabled`, `game_address`, resource limits (`cpu_limit`, `memory_mb`, `disk_mb`), and `port_allocations`. A port allocation contains `bind_ip`, `start`, `end`, and `protocol`.

Only `GET /sparks/{id}` includes the read-only `capabilities` array with one entry per panel capability. Each entry has an `id` and a `state`: `available`, `outdated`, `unavailable`, or `unknown` (disconnected). `supported_version` is present for available and outdated entries; `latest_version` is present for all states except available. For example, `{ "id": "server.configure.v3", "state": "outdated", "supported_version": 2, "latest_version": 3 }`. Only `available` indicates the current version can be used. Inventory and provisioning responses omit the report. Use `remote_update_supported` for the inventory update action and `restart_policy_supported` for server configuration; an omitted flag means false.

| Method and path                               | Request and result                                                                                                                                                                            |
| --------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /sparks`                                 | Array of registered Sparks and their connectivity information.                                                                                                                                |
| `POST /sparks`                                | Send the Spark configuration. Returns `201` with the Spark and its `Location`.                                                                                                                |
| `GET /sparks/{id}`                            | Read one Spark.                                                                                                                                                                               |
| `PATCH /sparks/{id}`                          | Send the changed configuration fields. Returns the updated Spark.                                                                                                                             |
| `DELETE /sparks/{id}`                         | Remove the Spark registration when eligible.                                                                                                                                                  |
| `POST /sparks/{id}/enrollment`                | Send `{}` to issue an enrollment credential for an enabled Spark. Returns `201` with `token` and `expires_at`.                                                                                |
| `GET /sparks/{id}/logs/stream`                | Stream retained and new allowlisted Spark log messages as server-sent events (`sparks.manage`).                                                                                               |
| `GET /sparks/{id}/diagnostics`                | Probe the node on demand (`sparks.manage`). Returns connection status, negotiated version, and optional host measurements. See [Spark diagnostics](/Campfire/spark-agent/#spark-diagnostics). |
| `GET /sparks/{id}/metrics/history`            | CPU and memory history. Uses the same `from`, `to`, and `limit` parameters as [server history](/Campfire/api/servers/#inventory-and-measurements).                                            |
| `GET /sparks/update-status`                   | Read panel-wide Spark release and update-check status.                                                                                                                                        |
| `POST /sparks/{id}/update`                    | Send `version` and optionally `force` to reinstall that version. Returns `202` with `version`.                                                                                                |
| `POST /sparks/{id}/prune`                     | Send `{}` to remove eligible unused Docker resources and return the prune result.                                                                                                             |
| `GET /sparks/access-options`                  | Lists possible user and role subjects for Spark access.                                                                                                                                       |
| `GET /sparks/{id}/access`                     | Returns current `grants`, `subject_users`, and `subject_roles`.                                                                                                                               |
| `POST /sparks/{id}/access/grants`             | Grant provisioning access to one `username` or platform `role_id`. Returns `204`.                                                                                                             |
| `PUT /sparks/{id}/access/grants/{grantID}`    | Set `access_role_id` on an existing grant. Only the server creator role (`2`) is supported. Returns `204`.                                                                                    |
| `DELETE /sparks/{id}/access/grants/{grantID}` | Remove a provisioning grant.                                                                                                                                                                  |
| `GET /sparks/{id}/roles`                      | Read the `role_ids` assigned to this Spark.                                                                                                                                                   |
| `PUT /sparks/{id}/roles`                      | Replace the assigned role list with `{"role_ids":[…]}`.                                                                                                                                       |

`DELETE /sparks/{id}` is blocked by assigned servers, unfinished jobs involving the Spark as source or destination, and [independent local backup archives](/Campfire/server-backups/#server-deletion-and-independent-archives). After moving or deleting servers, export any archives you need and explicitly delete the independent archives stored on that Spark.

For `POST /sparks/{id}/update`, copy `latest_version` from `GET /sparks/update-status` into `version`. This is the Spark build bundled with the running panel, not a choice of releases. The Spark must be enabled and connected. Wait for active operations, transfers and uploads to finish.

A normal update requires an eligible upgrade and supports `spark.self-update.v1` or `spark.self-update.v2`. Set `"force": true` to install the bundled build even if the installed version is the same or newer. This requires `spark.self-update.v2`; `remote_update_supported` alone is not enough. A stale version or unsupported action returns `409`.

## Embers

All routes in this group require `embers.manage`. Local preview, import and replacement accept a [definition object](/Campfire/ember-schema/) or a JSON wrapper with a `definition` string and optional `source_url` and `acknowledge_warnings`.

| Method and path                     | Request and result                                                                                                                                 |
| ----------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /embers`                       | List imported Ember definitions.                                                                                                                   |
| `GET /embers/catalog`               | Browse the official catalog. Returns `commit` and `entries` with `slug`, optional `art_url`, commit-pinned `preview_url`, and branch `update_url`. |
| `GET /embers/{id}`                  | Fetch a single Ember.                                                                                                                              |
| `POST /embers/preview`              | Preview the submitted definition and inspect import warnings.                                                                                      |
| `POST /embers/preview-url`          | Send `{"url":"…"}` to fetch and preview an upstream definition.                                                                                    |
| `POST /embers`                      | Import a definition. Returns `201`, the Ember, and its `Location`.                                                                                 |
| `PUT /embers/{id}`                  | Replace the named Ember with the submitted definition. Returns `201` and the Ember.                                                                |
| `DELETE /embers/{id}`               | Remove the imported definition when eligible.                                                                                                      |
| `GET /embers/updates`               | List stored upstream update-check results.                                                                                                         |
| `POST /embers/{id}/check-update`    | Send `{}` to check the source and return update information.                                                                                       |
| `POST /embers/{id}/download-update` | Send `{}` to download a candidate and return its preview for review. Apply it through the replacement endpoint.                                    |

1. **Preview** with `POST /embers/preview`, `POST /embers/preview-url` or `POST /embers/{id}/download-update`. None saves the Ember. Inspect `errors` even on `200`; fix any errors and preview again.
2. **Review** the converted `ember` and `warnings`. If any warning lacks `informational: true`, the write requires `"acknowledge_warnings": true`. Acknowledgment cannot override errors.
3. **Save** with `POST /embers` for a new import or `PUT /embers/{id}` to keep the existing ID. In the wrapper, send the preview's original `definition` string unchanged, not the converted `ember` object or the entire preview.

To keep checking the same upstream source, send the preview's `ember.updateUrl` as `source_url` on import or replacement. It overrides any URL in the definition. For a catalog entry, preview its commit-pinned `preview_url` but send its branch `update_url` as `source_url` so future checks can find newer versions.

## Plugin sidebar pages

Use your own browser session, not a token or **View as**. No administrator
permission is needed to open an approved sidebar page.

| Method and path                         | Result                                           |
| --------------------------------------- | ------------------------------------------------ |
| `GET /plugin-pages`                     | Enabled sidebar pages, without package contents. |
| `GET /plugin-pages/{pluginID}/{pageID}` | Selected document as JSON, not executable HTML.  |

Each list item has `plugin_id`, `plugin_name`, `id`, `name`, `location` and
`revision`. Pass that revision as `X-Plugin-Revision` to read a document.
A missing, disabled, outdated or mismatched page returns `404`. Never insert
the returned `html` into a trusted document. See [page isolation](/Campfire/plugins/features/#plugin-pages)
and [server tabs](/Campfire/api/servers/#plugin-tabs).

## Plugins

Only a signed-in administrator using a browser session can use these routes. Campfire rejects **View as** sessions and bearer tokens, even with `*`. Include the session's `X-CSRF-Token` on every write, including preview.

For writes under `/plugins/{id}`, send the reviewed plugin's JSON `revision` in double quotes as `If-Match: "revision"`. [Retry](#plugin-activity-and-retries) requires the run's quoted revision instead.

Send exactly one strong, nonempty tag. A missing `If-Match` returns `428`; a malformed value, weak tag, wildcard or list returns `400`. A stale revision returns `412`. Review the changes before resubmitting. Never substitute the latest revision automatically.

| Method and path                           | Request                            | Result                                                                      |
| ----------------------------------------- | ---------------------------------- | --------------------------------------------------------------------------- |
| `GET /plugins`                            | —                                  | Array of plugin summaries.                                                  |
| `GET /plugins/updates`                    | —                                  | Array of [update statuses](#plugin-update-checks).                          |
| `POST /plugins/{id}/check-update`         | `{}`                               | Check the installed package's source and return its status.                 |
| `POST /plugins/{id}/download-update`      | `{"digest":"…"}`                   | Download the checked release for review as `application/zip`.               |
| `GET /plugins/actions/options`            | `server_id`                        | Enabled plugins with actions granted to this server.                        |
| `POST /plugins/{id}/actions/{actionID}`   | `{"server_id":"example-survival"}` | `202`. Queue a manual action. No response body.                             |
| `POST /plugins/preview`                   | ZIP                                | Validated manifest.                                                         |
| `POST /plugins`                           | ZIP                                | `201` plugin view, `installed` and not running.                             |
| `GET /plugins/{id}`                       | —                                  | Plugin view for the manifest ID, for example `community.telegram`.          |
| `PUT /plugins/{id}/package`               | ZIP                                | Replace with a newer version of the same plugin. Returns the updated view.  |
| `POST /plugins/{id}/rollback`             | `{}`                               | Restore the previous package and return its view.                           |
| `PUT /plugins/{id}/configuration`         | Configuration                      | Save settings and server scope. Returns the updated view.                   |
| `POST /plugins/{id}/enable`               | Approval                           | Approve the active package and enable it. Returns the updated view.         |
| `POST /plugins/{id}/disable`              | `{}`                               | Stop execution without deleting settings or data. Returns the updated view. |
| `DELETE /plugins/{id}`                    | —                                  | `204`. Delete plugin data and credentials. Audit history remains.           |
| `GET /plugins/{id}/activity`              | `page`, `page_size`                | Page of runs.                                                               |
| `POST /plugins/{id}/activity/{run}/retry` | `{}`                               | `204`. Queue a failed run for retry while enabled.                          |

### Packages and plugin views

Send the `.campfire-plugin` ZIP as the raw body (up to 16 MiB), not multipart or JSON. Preview returns the manifest without installing or granting access. Install or replace with the same bytes you [reviewed](/Campfire/plugins/#install-and-approve).

Uploads time out after two minutes (`408`, `plugin.upload_timeout`). Oversized packages return `413` (`plugin.too_large`). Allow three minutes including validation. If a write loses its response, check the installed version before retrying.

`GET /plugins` returns summaries with `id`, `name`, `version`, `revision`, `state`, `server_count`, `has_update_url`, `failures`, `updated_at` and an optional `error`. Use `has_update_url` to identify which revisions can be checked without loading their manifests. Delivery status can change without a new revision.

`GET /plugins/{id}` returns `manifest`, `digest`, `revision`, `state` (`installed`, `enabled`, `disabled` or `faulted`), non-secret `settings`, `configured_secrets` (key names only), `server_ids`, `failures`, `updated_at` and an optional `error`. If present, `previous_manifest` describes the rollback package, not old configuration values.

For a manifest with `auth_provider`, plugin views (including write responses) include `auth_callback_url` when the configured panel origin supports sign-in. Register this exact URL with the issuer. It uses the normalized `CAMPFIRE_PUBLIC_URL`, not the request host. The field is omitted if no public URL is set or the origin uses HTTP outside loopback. In that case the provider is unavailable for sign-in and linking, even if the plugin is enabled. A callback URL alone does not indicate approval: use `GET /auth/session` for available providers. Package previews return only the manifest.

Disable an enabled plugin before [replacement, rollback or removal](/Campfire/plugins/#update-disable-or-remove). Replacement and rollback preserve settings with matching keys and types and discard the rest. Disabling pauses schedules; re-enabling does not resume them. Removal deletes schedule definitions but preserves schedule execution and audit history.

### Plugin update checks

`GET /plugins/updates` lists only installations with an [update URL](/Campfire/plugins/manifest/#update-url). Each item contains `id`, the current installation `revision`, `automatic`, `checked_at` (Unix seconds, `0` before the first check) and `available`. A newer release includes the candidate `version` and `digest`. An optional localized `error` describes a failed check, not a plugin execution failure.

`check-update` checks the installed source immediately, regardless of `automatic`. A completed check returns `200` even when the publisher cannot be reached or the package is invalid. Inspect `error` before treating `available: false` as up to date. Checking does not advance the installation revision. To stop daily checks, send `automatic: false` in the [plugin configuration](#plugin-configuration).

For `download-update`, send the **candidate digest** from the check, not the installed digest. The panel downloads and validates the archive again. A stale revision returns `412`; a changed candidate returns `409`. In either case, refresh the status and review again. Neither checking nor downloading installs code. Preview the returned bytes, disable the plugin if necessary and send the same bytes to `PUT /plugins/{id}/package` with the reviewed disabled revision. [Approve the replacement](/Campfire/plugins/#install-and-approve) separately.

Checks and downloads can return `503` (`plugin.update_busy`) if another check is still running, or `504` (`plugin.update_timeout`) if the check exceeds its time limit. Try again later. Allow up to three minutes for a package download including the transfer to your client.

### Plugin configuration

`PUT /plugins/{id}/configuration` requires the current `digest`, a `settings` object and a `server_ids` array of up to 256 distinct IDs. **This replaces all non-secret settings and server assignments.** Resend those you want to keep, even when rotating a credential.

For a plugin with an update URL, include the optional top-level boolean `automatic` to save [daily check consent](#plugin-update-checks). Omitting it preserves current consent. A rejected configuration changes neither settings nor consent. Changing only consent leaves the installation revision and running work intact.

Use strings for all values inside `settings`, including booleans and integers. For secrets only, omit the key to keep its value, send a new string to replace it, or send `""` to delete it.

For a plugin declaring `auth_provider`, set `settings._auth_client_id` and optionally the write-only `settings._auth_client_secret`. Both are reserved for Campfire. See [sign-in providers](/Campfire/plugins/#sign-in-providers).

For a plugin declaring a `webhook` trigger, set `settings._webhook_secret` to a random signing key (32–4,096 UTF-8 bytes). It is required to enable the plugin. Its name appears in `configured_secrets` when set, but it is not a manifest setting and the plugin cannot read it. The key applies to every webhook action and assigned server in this installation.

Select servers from `GET /servers`, excluding those with `deletion_pending: true`. If any server is unavailable, Campfire rejects the entire update with `400` (`plugin.scope_unavailable`).

Saving while enabled applies the configuration immediately without another approval. Required values must remain set. Removing a server pauses its plugin schedules, cancels pending runs and permanently discards the inputs needed to retry failed runs. `server_ids: []` removes every assignment without disabling the plugin. Servers that remain assigned keep their queued work, which uses the settings in effect when execution starts.

```json
{
  "digest": "<current digest>",
  "settings": { "chat_id": "-100123456", "bot_token": "<secret>" },
  "server_ids": ["example-survival"],
  "automatic": false
}
```

### Plugin approval

`POST /plugins/{id}/enable` requires the active digest and all requested permissions and hosts. Both arrays are required: send `permissions: []` or `hosts: []` when empty, never `null`. Server assignments belong to configuration. Each update or rollback requires fresh approval.

```json
{
  "digest": "<current digest>",
  "permissions": ["events.power", "events.backups", "http"],
  "hosts": ["api.telegram.org"]
}
```

### Plugin actions

Action options contain `plugin_id`, `plugin_name`, `plugin_digest` and the manifest's [actions](/Campfire/plugins/features/#named-actions). Use the [schedules API](/Campfire/api/automation/#plugin-actions) for `schedule`, the [signed endpoint](#plugin-webhooks) for `webhook` and the reviewed plugin revision for direct `manual` actions. `202` means queued, not completed.

Direct actions share [limits with delegated runs](/Campfire/api/servers/#manual-plugin-actions). Wait before retrying `429` (`plugin.manual_limit`) or `409` (`plugin.queue_full`).

The `plugin.run` audit record for an accepted direct action identifies the caller and target `plugin:<id> action:<actionID> server:<serverID> run:<invocationID>`. Match `run:<invocationID>` to `event_id` `action:<invocationID>` in plugin activity, not to the numeric run `id`.

### Plugin activity and retries

Runs contain `id`, `revision`, `server_id`, `event_id`, `type`, `state`, `attempts`, `can_retry`, `created_at`, `updated_at` and an optional `error`. Timestamps are Unix seconds. Action types are `manual.<actionID>`, `schedule.<actionID>` and `webhook.<actionID>`.

A run can be `pending`, `running`, `sending`, `delivered`, `failed` or `cancelled`. `delivered` means the plugin completed successfully. Campfire [retries safe transient failures](/Campfire/plugins/#execution-and-recovery) automatically, never failures after a possible write.

Successful runs that requested an inbox notification include `notice_outcome`: `created`, `duplicate` or `rate_limited`. The last two mean the message was suppressed. None of these outcomes confirms browser push or that a recipient read the message.

A successful run that requested a [server operation](/Campfire/plugins/#server-actions) reports `server_action` (`start`, `stop`, `restart`, `kill` or `backup`) and `server_action_outcome` (`accepted`, `cooldown` or `denied`). `kill` means force stop. Only `accepted` queues an execution and includes its `operation_id`. This identifies the operation in server **Activity** and the audit log, not the plugin invocation. Acceptance does not confirm that the operation succeeded.

`operation_available: true` means the operation is still available in server **Activity**. The run retains `operation_id` for audit correlation after the server or operation history is removed.

Retry only when `can_retry` is true. Use the positive decimal run `id` for `{run}` without a sign or leading zeros and its quoted `revision` for `If-Match`. Each attempt gets a new revision but keeps the run ID.

The original package must be enabled, the original grant and trigger must still match, and the queue must have space. `retry_blocked` or `error` explains why a retry is unavailable. If the queue fills before the retry, Campfire returns `409` (`plugin.queue_full`).

### Plugin errors

Invalid plugin input returns `400` (`plugin.invalid`); malformed JSON returns `400` (`request.invalid_json`). An unavailable service returns `503` (`plugin.unavailable`), and a missing or changed module returns `503` (`plugin.module_unavailable`).

An unknown plugin or run normally returns `404` (`plugin.not_found`). Both direct manual action endpoints instead return `409` (`plugin.conflict`) if the plugin, action or server assignment is missing. Reload and review the available actions before retrying.

## Plugin webhooks

| Method and path                                            | Request     | Result                             |
| ---------------------------------------------------------- | ----------- | ---------------------------------- |
| `POST /public/plugins/{id}/webhooks/{actionID}/{serverID}` | Signed JSON | `202`. Queued or already accepted. |

Use HTTPS and the installation's [signing key](#plugin-configuration), not a browser session, bearer token, CSRF token or plugin revision. The plugin must be enabled, the action must declare `webhook` and the server must be assigned. Send one valid JSON value (1–65,536 UTF-8 bytes), including an array, scalar or `null` if appropriate. The plugin receives the original body and delivery ID, not request headers. Never put the signing key in the URL or body.

Use the canonical path without percent-encoding the identifiers. Send each of these headers exactly once:

- `X-Campfire-Timestamp`: current Unix time in seconds, decimal with no sign or leading zeros. Campfire allows five minutes of clock skew in either direction.
- `X-Campfire-Delivery`: a unique ID matching `^[A-Za-z0-9_-]{1,128}$`. Use the same ID when retrying the same delivery.
- `X-Campfire-Signature`: lowercase hexadecimal HMAC-SHA256 using the UTF-8 key as written. Sign the timestamp, delivery ID, canonical path **including `/api/v1`** and raw body, in that order, separated by single LF bytes. Do not include the origin, query string or an extra trailing newline. Do not reformat the JSON after signing.

For example, set `CAMPFIRE_WEBHOOK_SECRET` in the sender's environment and replace the origin and three IDs below. This Python 3 example sends a real request and prints the HTTP status. The path names plugin `community.deploy`, action `release` and server `example-survival`.

```python
import hmac
import http.client
import json
import os
import time
import uuid

host = "campfire.example.org"
path = "/api/v1/public/plugins/community.deploy/webhooks/release/example-survival"
key = os.environ["CAMPFIRE_WEBHOOK_SECRET"].encode("utf-8")
delivery = uuid.uuid4().hex
body = json.dumps({"version": "1.2.3", "channel": "stable"}).encode("utf-8")
timestamp = str(int(time.time()))
message = f"{timestamp}\n{delivery}\n{path}\n".encode("utf-8") + body
headers = {
    "Content-Type": "application/json",
    "X-Campfire-Timestamp": timestamp,
    "X-Campfire-Delivery": delivery,
    "X-Campfire-Signature": hmac.new(key, message, "sha256").hexdigest(),
}
conn = http.client.HTTPSConnection(host, timeout=10)
try:
    conn.request("POST", path, body, headers)
    print(conn.getresponse().status)
finally:
    conn.close()
```

`202` acknowledges delivery, **not** completion. There is no synchronous plugin reply. Campfire accepts up to 30 new deliveries per minute per plugin ID. The rate limit and ten-minute delivery ID window span all actions and servers and survive reinstallation under the same plugin ID. An authenticated repeat during that window returns `202` without queuing more work, even with a fresh timestamp and signature. After the window, the same ID can cause new work.

- `400` or `413`: fix invalid JSON or reduce the body size.
- `401`: check the signature, clock, unescaped path, duplicate headers, enabled action and server grant.
- `429`: the rate limit or queue capacity was reached. `503` means the service is unavailable or the installation changed during authentication. Back off before retrying. Reuse the original delivery ID and body within the ten-minute window and sign again with the current time.

## Users and roles

User IDs and role IDs are numbers. For an administrative user edit, prefer `PATCH` and supply only the fields the operator changed. Accounts linked to OIDC take their name and email from the provider.

When using a remembered browser session, sign in again after 15 minutes before creating a user, resetting MFA, or changing a user's password, email, role, or enabled status. Otherwise the panel returns `403` with `auth.recent_authentication_required`.

| Method and path                  | Access                            | Request and result                                                                                                                                                                         |
| -------------------------------- | --------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GET /users`                     | `users.manage`                    | List users.                                                                                                                                                                                |
| `POST /users`                    | `users.manage`                    | Send `username`, `email`, `name`, `role_id`, and `password`. Optionally set `disabled`. A password can be omitted when OIDC auto-linking by email is enabled. Returns `201` with the user. |
| `PATCH /users/{userID}`          | `users.manage`                    | Update the supplied `name`, `email`, `password`, `role_id`, or `disabled`. Returns the updated user.                                                                                       |
| `PUT /users/{userID}`            | `users.manage`                    | Requires `role_id` and defaults an omitted `disabled` to false. Returns the updated user.                                                                                                  |
| `DELETE /users/{userID}`         | `users.manage`                    | Delete the user after transferring owned servers and ensuring another administrator can sign in. Returns `204`.                                                                            |
| `POST /users/{userID}/reset-2fa` | Interactive administrator session | Remove another user's authenticators and recovery codes. Bearer tokens cannot authorize this operation.                                                                                    |
| `GET /roles`                     | `roles.manage`                    | List roles with IDs, scope, and permissions.                                                                                                                                               |
| `POST /roles`                    | `roles.manage`                    | Send `name`, `scope` (`platform` or `server`), and `permissions`. Returns `201` with the role.                                                                                             |
| `PUT /roles/{roleID}`            | `roles.manage`                    | Replace `name` and `permissions` and resend the existing `scope`. Returns the updated role.                                                                                                |
| `DELETE /roles/{roleID}`         | `roles.manage`                    | Remove an unassigned custom role. Returns `204`.                                                                                                                                           |

**Deleting a user:** Follow the [deletion checklist](/Campfire/authentication/#delete-a-user).
Use `PUT /servers/{id}/owner` for each owned server. Deletion pauses schedules
that run as this user and retains the historical profile, username and linked
OIDC identity. Deleting the account does not free those identifiers for reuse.

**Custom roles:** `permissions` grants access, unlike [token scopes](/Campfire/authentication/tokens/#platform-token-scopes),
which only narrow it. A `platform` role accepts `[]` or `["servers.create"]`,
not administrative scopes such as `users.manage`. For a `server` role, send
one or more IDs from `GET /permissions`. Campfire adds the [prerequisites](/Campfire/authentication/permissions/#permission-hierarchy),
including `server.view`.

`PUT` replaces the whole permissions list, not just the entries you change.
The scope cannot change. Roles with `builtin: true` cannot be edited or deleted.
Before deleting a custom role, replace any server grants that use it as
`access_role_id` or reassign users who hold it as their platform role. Deleted
users' retained profiles still count.

## Browser account routes

Use the stable `code` when handling API errors; `error` is the human-readable message. Campfire checks `Accept-Language` in preference order, preferring an exact regional match. If no requested language matches, it tries the account preference, then English. `Content-Language` identifies the language returned. Campfire translates its own diagnostics, not quoted provider output, filenames, or user-supplied values.

These routes serve the panel's interactive flows. Bearer credentials are rejected on `/auth/*` and `/tokens`, including token listing. For an external client, [create a personal API token](/Campfire/api/#make-your-first-request). Setup, login, session discovery, and the OIDC redirect/callback can be reached before a session exists. Authenticated browser writes require the session's `X-CSRF-Token`.

When starting OIDC from a notification, use `?inbox=true` on GET or `"inbox": true` in the POST body to return to Campfire's inbox. This is a fixed destination, not a redirect URL.

**Remembered sessions** (`stay_signed_in: true`) require a fresh sign-in after 15 minutes to link an OIDC account, start or confirm MFA enrollment, add an SSH key or create an API token. The same limit applies to [sensitive user administration](#users-and-roles). Activity does not restart the clock. Standard sessions do not have this limit.

On `403` (`auth.recent_authentication_required`), sign in again and use the new session's CSRF token. If the window closes during OIDC linking, the callback redirects with `oidc_error=recent_authentication_required`. Restart the link after signing in.

**Sign-in options:** `GET /auth/session` reports `local_login` separately from `login_providers`. Each listed provider has an `id`, `name`, `linked` and `auto_link_email`. Both flags are false when signed out. The built-in OpenID Connect provider uses `id: "oidc"` and the `/auth/oidc/*` routes. When `auto_link_email` is true, administrators can pre-provision accounts by email without a local password. The list is omitted when no providers are available.

**Plugin sign-in:** Plugin entries also include `issuer` and an opaque `revision`. They require explicit linking and never support automatic email linking. Use the plugin ID in the routes below and send the revision shown with the selected issuer. If the provider changes, reload the session and ask the user to review the new provider before retrying. Linking requires a recent browser session and CSRF token. A failed callback redirects with `provider_error=1`, `recent_authentication_required` or `remembered_authentication_unavailable`. See [plugin sign-in](/Campfire/authentication/oidc/#plugin-sign-in).

**MFA enrollment:** Send the new authenticator's six-digit `code` to `POST /auth/mfa/confirm` within ten minutes, in the same session that started enrollment. The first device returns ten single-use `recovery_codes`. Store them securely now; they are shown only once. Additional devices return `{"recovery_codes":[]}` and leave existing codes valid.

| Method and path                         | Purpose                                                                                                                                                                                                              |
| --------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /auth/session`                     | Discover sign-in/setup state or read the current session and CSRF token.                                                                                                                                             |
| `POST /auth/setup`                      | Complete first-administrator setup with the host-issued setup token.                                                                                                                                                 |
| `POST /auth/login`                      | Sign in with local credentials and an MFA code when required. Send optional `"stay_signed_in": true` to request a longer session on this device.                                                                     |
| `POST /auth/logout`                     | End the current sign-in.                                                                                                                                                                                             |
| `GET /auth/oidc/start`                  | Redirect to the OpenID Connect provider for a standard session. A link cannot request a remembered session.                                                                                                          |
| `POST /auth/oidc/start`                 | Send `{ "stay_signed_in": true }` as JSON from the panel origin to request a longer session. Returns `{ "url": "…" }` for browser navigation.                                                                        |
| `GET /auth/oidc/callback`               | Complete the provider's redirect.                                                                                                                                                                                    |
| `POST /auth/oidc/link`                  | Begin linking the signed-in account. Returns a provider URL.                                                                                                                                                         |
| `POST /auth/plugins/{id}/start`         | Send `{ "revision": "…" }` as JSON from the panel origin with optional booleans `stay_signed_in` and `inbox`. Returns `{ "url": "…" }` for browser navigation.                                                       |
| `POST /auth/plugins/{id}/link`          | Send `{ "revision": "…" }` as JSON to start linking this provider to the signed-in account. Returns a provider URL.                                                                                                  |
| `GET /auth/plugins/{id}/callback`       | Complete a single-use sign-in or link for this provider in the initiating browser.                                                                                                                                   |
| `GET /auth/profile/history`             | Browser session only; unavailable in View as. Returns `items` (up to 50 newest retained audit records attributed to this user ID) and `retention_days` (0 means no age limit). No actor selector.                    |
| `GET /auth/profile/ssh-keys`            | List the signed-in account’s SFTP keys (`id`, `name`, `fingerprint`). These routes require an interactive session and are unavailable in View as.                                                                    |
| `POST /auth/profile/ssh-keys`           | Send `name` and one OpenSSH `public_key`. Returns `201` with key metadata. Up to 32 keys per profile.                                                                                                                |
| `DELETE /auth/profile/ssh-keys/{keyID}` | Revoke one of the signed-in account’s keys. Returns `204`.                                                                                                                                                           |
| `GET /auth/profile`                     | Read the current user's profile and local-password status.                                                                                                                                                           |
| `PUT /auth/profile`                     | Edit profile fields, including optional `language` (a supported language tag, or `""` for browser default), or change a local password with current credentials.                                                     |
| `GET /auth/profile/push`                | Read the VAPID public key (`public_key`) used by this browser to subscribe to push notifications.                                                                                                                    |
| `PUT /auth/profile/push`                | Register the browser's push subscription (`endpoint`, `keys.p256dh`, `keys.auth`) for the signed-in account and session. Returns `204`.                                                                              |
| `DELETE /auth/profile/push`             | Send `{ "endpoint": "…" }` to unsubscribe this device without affecting other devices. Returns `204`.                                                                                                                |
| `GET /auth/mfa`                         | Read enrollment and device status.                                                                                                                                                                                   |
| `POST /auth/mfa/enroll`                 | Begin an authenticator enrollment with a device `name`. Returns setup information and a QR code.                                                                                                                     |
| `POST /auth/mfa/confirm`                | Confirm the pending enrollment using `code`.                                                                                                                                                                         |
| `DELETE /auth/mfa/devices/{deviceID}`   | Remove an enrolled device with a verification `code`.                                                                                                                                                                |
| `DELETE /auth/mfa`                      | Disable the user's MFA with `password` and `code`.                                                                                                                                                                   |
| `GET /auth/sessions`                    | List the user's active sessions.                                                                                                                                                                                     |
| `DELETE /auth/sessions/{id}`            | Revoke one session.                                                                                                                                                                                                  |
| `DELETE /auth/sessions`                 | Revoke other sessions and stop push on other devices, including those whose sessions have expired.                                                                                                                   |
| `POST /auth/view-as`                    | Start an administrator preview of a `user_id`.                                                                                                                                                                       |
| `DELETE /auth/view-as`                  | End that preview.                                                                                                                                                                                                    |
| `GET /tokens`                           | Read the caller's token metadata, scopes, and server permission catalog.                                                                                                                                             |
| `POST /tokens`                          | Send `name`, `expires_in_days`, `scopes`, and optionally `allowed_ips` (up to 64 IPv4/IPv6 address or CIDR strings; omitted or `[]` allows any peer). Returns `201` with `token` metadata and the one-time `secret`. |
| `DELETE /tokens/{tokenID}`              | Revoke a personal API token. Returns `204`.                                                                                                                                                                          |

Personal history includes `plugin_id` and `operation_id` for operations requested by your direct plugin runs or by automated triggers under your approval. These match the [audit log](/Campfire/api/automation/#audit) fields.
