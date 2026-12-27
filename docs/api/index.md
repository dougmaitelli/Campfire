---
title: Panel API reference
description: Authenticate an external tool and make HTTP requests to your Campfire panel.
---

Use the panel's HTTP API to build a server dashboard, run scheduled work, or integrate Campfire with another service. The base URL is **your panel's origin followed by `/api/v1`**. The endpoint tables below use paths relative to that base. For mods that publish game state or events from inside a game container, see [Game integrations](/Campfire/game-integrations/).

[Connect an MCP client](/Campfire/mcp/) at `/mcp` on the same HTTPS origin, outside `/api/v1`.

## Make your first request

1. Sign in to your panel and open **My profile → Actions → API tokens**.
2. Name the token and choose an expiry of 1–365 days. Uncheck **All my current permissions**, select only **View server** (`server.view`), and choose **Create token**. Copy the secret immediately; you cannot retrieve it later.
3. Send this request over HTTPS to your panel, replacing `<token>` with the secret.

```http
GET /api/v1/servers HTTP/1.1
Host: campfire.example.org
Authorization: Bearer <token>
```

The `200 OK` response is an array of servers. This example shows three fields from one entry. Use its `id` when a route calls for `{id}`. An empty array means this credential has no visible servers.

```json
[
  {
    "id": "example-survival",
    "name": "Survival",
    "permissions": ["server.view"]
  }
]
```

Next, follow the [integration guide](/Campfire/api/guide/) to start a server,
restore a backup, stream console output, or page through the audit log.

## Choose scopes

Campfire checks both the token's scopes and its owner's current permissions on the requested resource. For example, an account with access to two servers can have different effective permissions on each. Read the `permissions` array on each server before offering an action.

| Task                                            | Scopes to select                                                                  |
| ----------------------------------------------- | --------------------------------------------------------------------------------- |
| Read inventory, status, metrics, or game events | `server.view`                                                                     |
| Follow live console output                      | `server.view` and `server.console.read`                                           |
| Start or stop a server                          | `server.view` and `server.operate`                                                |
| Download an existing server backup              | `server.view` and `server.backups.download`                                       |
| Run an existing restart schedule                | `server.view`, `server.schedules.run`, and access to perform the scheduled action |
| Export platform audit history                   | `audit.view` on an account with audit access                                      |
| Read and mark the account's notifications       | `notifications.read` and `notifications.write`                                    |

Include `server.view` when selecting any other `server.*` scope. Campfire adds prerequisite scopes at creation. For example, `server.files.read` also includes the underlying operation and console-reading permissions. See the [server permission hierarchy](/Campfire/authentication/permissions/#permission-hierarchy) and [platform scope catalog](/Campfire/authentication/tokens/#platform-token-scopes).

Select `*` alone for all token-eligible access held by the account. Even with `*`, plugin management, plugin schedules, plugin pages and direct plugin actions require your own browser session. `server.plugins.run` is a server permission, not a token scope.

## HTTP conventions

[Plugin webhooks](/Campfire/api/administration/#plugin-webhooks) use a signed
JSON body and a dedicated key instead of a token or browser session.

- For token authentication, send `Authorization: Bearer <token>` over HTTPS. Standalone clients can omit cookies, `Origin`, and CSRF headers. For browser sessions, omit `Authorization` and use the session cookie plus `X-CSRF-Token` for writes. The [/auth and /tokens routes](/Campfire/api/administration/#browser-account-routes) are for the panel's interactive sign-in and account flows.
- For JSON requests, send one object with `Content-Type: application/json` unless the endpoint specifies otherwise. Send `{}` when an empty object is required. Plugin webhooks accept any single JSON value. [Plugin package uploads](/Campfire/api/administration/#packages-and-plugin-views) require an administrator session and raw ZIP bytes. Requests without a body, such as `GET /servers`, do not need a `Content-Type` header.
- Responses default to JSON. File downloads use `application/octet-stream`, backup downloads use `application/gzip`, game-event attachments use their recorded media type, and the live console uses `text/event-stream`. Browser OIDC sign-in uses HTTP redirects.
- `201` means a resource was created. `202` means work was accepted and may still fail. Follow its status or execution history. `204` has no response body.
- Percent-encode path segments and query values that contain spaces or other reserved characters.
- A **page** in the reference accepts `page` (default `1`) and `page_size` (default `20`, maximum `100`). Plain arrays such as `GET /servers` have no page envelope. An empty page looks like this:

```json
{
  "items": [],
  "pagination": {
    "page": 1,
    "page_size": 20,
    "total_items": 0,
    "total_pages": 0
  }
}
```

### Errors and retries

API errors generally include a JSON `error` string for display. Branch on the HTTP status. For example, a reverse proxy can return a non-JSON error before the request reaches Campfire.

| HTTP status         | What the client should do                                                                                              |
| ------------------- | ---------------------------------------------------------------------------------------------------------------------- |
| `400`, `413`, `415` | Check the request fields, size limit, and content type respectively.                                                   |
| `401`               | Supply a valid credential. Check expiry or revocation before trying again.                                             |
| `403`, `404`        | Check the token's scopes, current grants, and resource ID. A server outside the account's visibility can return `404`. |
| `409`               | Check for a busy resource, conflicting allocation, or a file that changed during a download or staged upload.          |
| `412`               | A precondition failed. For `write` or `upload.begin`, check the destination again before retrying.                     |
| `429`               | Honor `Retry-After` when present.                                                                                      |
| `5xx`               | Retry reads with bounded backoff. If a write timed out, inspect the resource, job, or execution before repeating it.   |

## Find an endpoint

| To work with                                                       | Read                                                         |
| ------------------------------------------------------------------ | ------------------------------------------------------------ |
| Servers, lifecycle actions, metrics, events, and console streams   | [Servers and monitoring](/Campfire/api/servers/)             |
| File operations, backup archives, and imports                      | [Files and backups](/Campfire/api/storage/)                  |
| Schedules, execution history, copies, transfers, jobs, and audit   | [Schedules, jobs, and audit](/Campfire/api/automation/)      |
| Notifications, public status, and Discord                          | [Notifications and publishing](/Campfire/api/publishing/)    |
| Provisioning, Sparks, Embers, plugins, accounts, roles, and grants | [Administration and accounts](/Campfire/api/administration/) |
