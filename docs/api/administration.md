---
title: Administration and accounts API
description: Provision servers, administer Sparks and Embers, grant access, and identify browser-only account routes.
---

Paths are relative to `/api/v1`. Platform scopes narrow the token owner's existing rights. A tool that creates servers can use provisioning options without needing access to global Spark or Ember administration.

## Appearance

| Method and path      | Access | Result                                                                                        |
| -------------------- | ------ | --------------------------------------------------------------------------------------------- |
| `GET /public/themes` | Public | Array of installed manifests (`file`, `name`, `version`, `base`, `tokens`) in filename order. |

Entries retain the version 1 shape. `tokens` includes validated, normalized appearance properties, not the raw optional `appearance` object from disk. An empty installation returns `[]`; built-in themes ship with the panel and are not listed. See [installed panel themes](/Campfire/configuration/#installed-panel-themes) for the file format.

## Panel updates

| Method and path            | Access                 | Result                                                                                                           |
| -------------------------- | ---------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `GET /panel/update-status` | Administrator with `*` | `{"available_version":"v1.2.3"}` when a newer stable Campfire release is known; otherwise `{}`. No installation. |

## Provisioning and access

| Method and path                                | Access                          | Request and result                                                                                                                                                                      |
| ---------------------------------------------- | ------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /permissions`                             | Authenticated                   | Array of server permission definitions with `id`, `group`, `label`, and `requires`. For the caller's effective grants on a particular server, read that server's `permissions` instead. |
| `GET /provisioning`                            | `servers.create`                | Returns available `sparks`, `embers`, and `s3_available` for the server creation form.                                                                                                  |
| `GET /provisioning/access`                     | `servers.create`                | Returns assignable server `roles`, `subject_users` and `subject_roles` for sharing a new server.                                                                                        |
| `GET /servers/{id}/access`                     | Owner or administrator with `*` | Current `owner`, `members`, `grants`, assignable `roles`, and possible subjects.                                                                                                        |
| `POST /servers/{id}/access/grants`             | Owner or administrator with `*` | Send `access_role_id` and exactly one subject, `username` or numeric platform `role_id`. Returns `204`.                                                                                 |
| `DELETE /servers/{id}/access/grants/{grantID}` | Owner or administrator with `*` | Remove the grant by its `id`. Returns `204`.                                                                                                                                            |
| `POST /servers/{id}/members`                   | Owner or administrator with `*` | Assign one user by `username` and server `role_id`.                                                                                                                                     |
| `DELETE /servers/{id}/members/{userID}`        | Owner or administrator with `*` | Remove an individual's membership.                                                                                                                                                      |
| `PUT /servers/{id}/owner`                      | `servers.manage_all`            | Send `{"user_id":123}` to reassign ownership. Returns the updated access details.                                                                                                       |

For discovery without downloading all Ember definitions, request `GET /provisioning?page=1&page_size=20`. `sparks` and `embers` are separate numbered pages of `{id, name}`. With `spark_id`, `ember_id`, or both, the numbered endpoint returns only the selected resources. The Spark's `port_allocations` is a page of free ranges; the Ember lists images, required ports, startup choices and visible editable variables. A variable's `can_omit` indicates that its default satisfies the declared constraints. The response does not include default values or startup command bodies.

For example, to grant a user a server role, look up the role in the server's `/access` response. If its ID is `7`, send `{"username":"alex","access_role_id":7}` to `/access/grants`. When assigning the same server role to a group, replace `username` with the group's numeric `role_id`. See [accounts and access](/Campfire/authentication/) for how the resulting grants combine.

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
| `DELETE /sparks/{id}/access/grants/{grantID}` | Remove a provisioning grant.                                                                                                                                                                  |
| `GET /sparks/{id}/roles`                      | Read the `role_ids` assigned to this Spark.                                                                                                                                                   |
| `PUT /sparks/{id}/roles`                      | Replace the assigned role list with `{"role_ids":[…]}`.                                                                                                                                       |

## Embers

All routes in this group require `embers.manage`. Preview and import accept a definition object or a wrapper containing a `definition` string, optional `source_url`, and `acknowledge_warnings`. See the [Ember schema](/Campfire/ember-schema/) for the game definition itself.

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
the returned `html` into a trusted document. See [page isolation](/Campfire/plugin-development/#plugin-pages)
and [server tabs](/Campfire/api/servers/#plugin-tabs).

## Plugins

Only a signed-in administrator using a browser session can use these routes. Campfire rejects **View as** sessions and bearer tokens, even with `*`. Include the session's `X-CSRF-Token` on every write, including preview.

For every write under `/plugins/{id}`, send `X-Plugin-Revision` with the opaque `revision` from the plugin view you reviewed. **Retry** uses the `revision` from the activity run instead. Each execution attempt gets a new revision, even when a manual retry reuses the run ID. A missing header returns `400`; a stale decision returns `409`. Reload and review the changes before submitting again. Do not automatically substitute the latest revision.

Send a `.campfire-plugin` ZIP as the raw request body (up to 16 MiB), not a multipart form or a JSON string. Preview the same bytes before installing or updating. Review the manifest's `permissions`, `network.hosts`, settings, subscriptions, pages and actions; compare them with the installed manifest before replacing a package. Preview does not install the plugin or grant access.

| Method and path                           | Request                            | Result                                                                      |
| ----------------------------------------- | ---------------------------------- | --------------------------------------------------------------------------- |
| `GET /plugins`                            | —                                  | Array of plugin summaries.                                                  |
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

`GET /plugins` returns summaries with `id`, `name`, `version`, `revision`, `state`, `server_count`, `failures`, `updated_at` and an optional `error`. Use `GET /plugins/{id}` for the full view. A new revision means the reviewed configuration may be stale; delivery status can change without a new revision.

Action options contain `plugin_id`, `plugin_name`, `plugin_digest` and the manifest's [actions](/Campfire/plugin-development/#named-actions). Use `schedule` actions with the [schedules API](/Campfire/api/automation/#plugin-actions). For a direct `manual` action, review the plugin view and send its `revision` header as above. For `webhook`, use the [signed endpoint](#plugin-webhooks). A `202` means accepted, not completed. Check plugin activity for `manual.<actionID>`, `schedule.<actionID>` or `webhook.<actionID>` runs. The `event_id` for an action is `action:` followed by its invocation ID.

Both direct action endpoints share the [same limits](/Campfire/api/servers/#manual-plugin-actions). Wait before retrying a `429` (`plugin.manual_limit`) or `409` (`plugin.queue_full`).

For an accepted direct action, including a [delegated server action](/Campfire/api/servers/#manual-plugin-actions), the `plugin.run` audit record identifies the caller and has the target `plugin:<id> action:<actionID> server:<serverID> run:<invocationID>`. Match `run:<invocationID>` to `event_id` `action:<invocationID>` in Plugin Activity, not to the numeric run `id`.

A plugin view includes `manifest`, `digest`, `revision`, `state` (`installed`, `enabled`, `disabled` or `faulted`), non-secret `settings`, `configured_secrets` (key names only), `server_ids`, `failures`, `updated_at` and an optional `error`. When available, `previous_manifest` describes the rollback package, including its subscription filters and setting definitions, not old configuration values. Disable an enabled plugin before replacing or rolling back the package, or removing it. Warn before losing configured values whose keys or types change, and ask for confirmation before removal.

**Configuration** requires `digest` from the current view, a `settings` object and an explicit `server_ids` array. Use strings for all setting values, including booleans and integers. Omit a secret key to keep its value, send a new string to replace it, or send `""` to delete it.

For a plugin declaring a `webhook` trigger, set `settings._webhook_secret` to a random signing key (32–4,096 UTF-8 bytes). It is required to enable the plugin. Its name appears in `configured_secrets` when set, but it is not a manifest setting and the plugin cannot read it. The key applies to every webhook action and assigned server in this installation.

Select servers from `GET /servers`, excluding those with `deletion_pending: true`. If a selected server becomes unavailable, the panel returns `400` (`plugin.scope_unavailable`) without saving any changes. Refresh the server list and review the selection before submitting again.

Saving while enabled applies the configuration immediately without another approval. Required values must remain set. New servers are never added automatically. Removed servers lose access and their pending runs are cancelled. Other servers retain their queued work, which uses the settings in effect when execution starts. Send `server_ids: []` to stop receiving events without disabling the plugin.

```json
{
  "digest": "<current digest>",
  "settings": { "chat_id": "-100123456", "bot_token": "<secret>" },
  "server_ids": ["example-survival"]
}
```

**Approval** must match the active digest and all requested permissions and hosts. Send `hosts: []` for no network destinations. Server assignments belong to configuration, not approval. Review and approve again after each update or rollback.

```json
{
  "digest": "<current digest>",
  "permissions": ["events.power", "events.backups", "http"],
  "hosts": ["api.telegram.org"]
}
```

Runs contain `id`, `revision`, `server_id`, `event_id`, `type`, `state`, `attempts`, `can_retry`, `created_at`, `updated_at` and an optional `error`. Timestamps are Unix seconds. Use the run's positive decimal `id` for `{run}` without a sign or leading zeros, not `event_id`. A run can be `pending`, `running`, `sending`, `delivered`, `failed` or `cancelled`. `delivered` means the plugin completed successfully. Campfire retries safe transient failures automatically. A failure after a possible write is terminal and cannot be retried.

Successful runs that requested an inbox notification include `notice_outcome`: `created`, `duplicate` or `rate_limited`. The last two mean the message was suppressed. None of these outcomes confirms browser push or that a recipient read the message.

A successful run that requested a [server operation](/Campfire/plugins/#server-actions) reports `server_action` (`start`, `stop`, `restart`, `kill` or `backup`) and `server_action_outcome` (`accepted`, `cooldown` or `denied`). `kill` means force stop. Only `accepted` queues an execution and includes its `operation_id`. This identifies the operation in server **Activity** and the audit log, not the plugin invocation. Acceptance does not confirm that the operation succeeded.

Link to server **Activity** only when `operation_available` is `true`. The plugin run retains `operation_id` for audit correlation after the server or its operation history is removed.

Retry only when `can_retry` is true. The original package must be enabled, the original grant and event must still match, and the queue must have space. For a blocked failure, `retry_blocked` or `error` explains why. If the queue fills after you load the page, retry returns `409` (`plugin.queue_full`); refresh activity and wait for capacity before trying again.

For preview, installation and replacement, the panel allows two minutes to receive the package. An upload timeout returns `408` (`plugin.upload_timeout`); an oversized package returns `413` (`plugin.too_large`). Allow three minutes for the full request, including validation. If the connection closes without a response during installation or replacement, check the installed version before retrying.

Invalid input returns `400` (`plugin.invalid`), an unknown plugin or run `404` (`plugin.not_found`), and an unavailable service `503` (`plugin.unavailable`). A missing or changed module
returns `503` (`plugin.module_unavailable`). For `409` (`plugin.conflict`), reload the current state and review it before retrying.

## Plugin webhooks

| Method and path                                            | Request     | Result                             |
| ---------------------------------------------------------- | ----------- | ---------------------------------- |
| `POST /public/plugins/{id}/webhooks/{actionID}/{serverID}` | Signed JSON | `202`. Queued or already accepted. |

Use HTTPS and the installation's [signing key](#plugins), not a browser session, bearer token, CSRF token or plugin revision. The plugin must be enabled, the action must declare `webhook` and the server must be assigned. Send 1–65,536 bytes of valid UTF-8 JSON. The plugin receives the original body and delivery ID, not request headers. Never put the signing key in the URL or body.

Send these headers:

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

`202` acknowledges delivery, **not** completion. There is no synchronous plugin reply. Campfire accepts up to 30 new deliveries per minute per installation. It remembers delivery IDs across all actions and servers of that plugin for ten minutes. An authenticated repeat during that window returns `202` without queuing more work, even with a fresh timestamp and signature. After the window, the same ID can cause new work.

- `400` or `413`: fix invalid JSON or reduce the body size.
- `401`: check the signature, clock, enabled action and server grant.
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
| `DELETE /users/{userID}`         | `users.manage`                    | Delete the user when eligible.                                                                                                                                                             |
| `POST /users/{userID}/reset-2fa` | Interactive administrator session | Remove another user's authenticators and recovery codes. Bearer tokens cannot authorize this operation.                                                                                    |
| `GET /roles`                     | `roles.manage`                    | List roles with IDs, scope, and permissions.                                                                                                                                               |
| `POST /roles`                    | `roles.manage`                    | Send `name`, `scope` (`platform` or `server`), and `permissions`. Returns `201` with the role.                                                                                             |
| `PUT /roles/{roleID}`            | `roles.manage`                    | Send the edited role definition. Returns the updated role.                                                                                                                                 |
| `DELETE /roles/{roleID}`         | `roles.manage`                    | Remove an eligible custom role.                                                                                                                                                            |

## Browser account routes

Use the stable `code` when handling API errors; `error` is the human-readable message. Campfire checks `Accept-Language` in preference order, preferring an exact regional match. If no requested language matches, it tries the account preference, then English. `Content-Language` identifies the language returned. Campfire translates its own diagnostics, not quoted provider output, filenames, or user-supplied values.

These routes serve the panel's interactive flows. Bearer credentials are rejected on `/auth/*` and `/tokens`, including token listing. For an external client, [create a personal API token](/Campfire/api/#make-your-first-request). Setup, login, session discovery, and the OIDC redirect/callback can be reached before a session exists. Authenticated browser writes require the session's `X-CSRF-Token`.

When starting OIDC from a notification, use `?inbox=true` on GET or `"inbox": true` in the POST body to return to Campfire's inbox. This is a fixed destination, not a redirect URL.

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
