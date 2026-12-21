---
title: Plugin development
description: Build and test sandboxed event handlers and server actions with TinyGo or another compiler targeting Campfire's WebAssembly API v1.
---

A plugin handles **one server event or action per invocation** in the panel. It can read its settings, keep private state, send inbox notifications, make HTTPS requests to approved destinations and request approved power operations or backups. It can also supply [isolated browser pages](#plugin-pages). It cannot run commands or talk to Spark directly. No Campfire rebuild, Go imports or extra service is required.

## Build the Telegram example

The [plugins directory](https://github.com/dougmaitelli/Campfire/tree/master/plugins) is a standalone Go module. It contains the [TinyGo SDK](https://github.com/dougmaitelli/Campfire/tree/master/plugins/sdk), a packaging script and four examples. It does not depend on the panel's Go module. You can copy that directory alone to develop plugins.

From the repository root, use a POSIX shell, Docker and Info-ZIP `zip`:

```sh
plugins/build.sh plugins/examples/telegram .cache/plugins/telegram.campfire-plugin
```

The script uses TinyGo 0.45.0 in a container with networking disabled. Only the initial image pull needs network access. To use a local installation of the same compiler instead, prefix the command with `TINYGO=tinygo`. Neither Docker nor TinyGo is needed to run a packaged plugin on the panel.

To test all examples in the full repository, also install Make, Node.js 24 or later, `unzip` and the Go version specified in `backend/go.mod`. Run:

```sh
make test-plugin-sdk
```

This builds fresh packages, checks Telegram's requests in Node.js and executes all four packages in Campfire's sandbox. Tests use local captures, not real credentials or network requests.

To check reproducibility, build to two filenames with the same toolchain and compare them with `cmp`. The script strips debug metadata and fixes ZIP entry order, mode and timestamps. Keep your own code free of build dates and absolute paths.

**Enabling the [Telegram example](/Campfire/plugins/#telegram-example) makes real requests.** Each attempt calls `sendMessage` once with up to 4,096 UTF-8 bytes of plain text. The `bot_token` secret goes in the URL path, never the message. Both `bot_token` and `chat_id` must fit 256 bytes each.

## Write a plugin

Copy [the backup example](https://github.com/dougmaitelli/Campfire/tree/master/plugins/examples/backup) to a new directory under `plugins/`. Give it a unique ID in `manifest.json` and edit `main.go`. This example needs only `events.backups` and `storage`. Its subscription selects `backup.succeeded`, so a failed backup never overwrites the last success.

```go
package main

import "github.com/dougmaitelli/Campfire/plugins/sdk"

func main() {}

//export handle
func handle() int32 { return sdk.Run(remember) }

func remember() int32 {
    var id [256]byte
    n := sdk.Read("event.id", id[:])
    if n <= 0 || n > len(id) || !sdk.Put("last_backup", id[:n]) {
        return sdk.Failed
    }
    return sdk.OK
}
```

Use TinyGo's `//export handle` exactly as shown. Campfire calls only `handle`, not `main` or `_initialize`. `sdk.Run` initializes the Go runtime inside the invocation before calling your function. The build targets `wasm-unknown` without WASI or a scheduler. Avoid libraries that require OS services or large amounts of code. For example, `encoding/json` can exceed the code budget; the Telegram example encodes just the two strings it sends.

`sdk.Read(key, out)` returns a byte count, `sdk.Missing` or `sdk.Invalid`. Check the count against `len(out)` before slicing. `sdk.Put(key, value)` returns a boolean; use `nil` to delete a key.

The `last_backup` key is shared by all assigned servers. For per-server storage, see the [backup digest](#named-actions). Settings and credentials are also shared and can change between invocations.

Build with `plugins/build.sh SOURCE_DIR OUTPUT.campfire-plugin`. Have an administrator [preview the package](/Campfire/plugins/#install-and-approve) to validate it against the panel's sandbox.

## Package and manifest

A `.campfire-plugin` is a ZIP with **nonempty regular files**, no encryption, directory entries, duplicate entries or extra files. Both the archive and the total expanded size must fit 16 MiB.

| File            | Requirements                                                                                    |
| --------------- | ----------------------------------------------------------------------------------------------- |
| `manifest.json` | Required; UTF-8 JSON, at most 64 KiB. No duplicate or unknown fields, uppercase keys or `null`. |
| `plugin.wasm`   | Required; a wasm32 module implementing the API below.                                           |
| `icon.png`      | Optional; at most 1 MiB and 1,024 pixels on either axis.                                        |
| `LICENSE`       | Optional; UTF-8 text, at most 128 KiB.                                                          |
| `ui/…`          | Required for [plugin pages](#plugin-pages) only.                                                |

The SDK packages the optional files if present in the source directory. Never include credentials. The digest identifies the entire archive, not just its executable.

- Set `schema` and `api_version` to the number `1`. The package format, plugin API and Campfire release are versioned independently.
- Use a stable `id` of at most 128 bytes, with at least two dot-separated segments. Each begins with a lowercase ASCII letter and continues with lowercase letters, digits, `_` or `-`.
- Set `version` to a three-part numeric string, for example `"version": "1.2.10"`. Each part has one to nine digits and no leading zeros except `0`. Prerelease and build suffixes are not allowed. An update must keep the ID and increase the version.
- Supply a nonblank `name` (up to 128 bytes). The `author` (128 bytes) and `description` (1,024 bytes) are optional but recommended. Display text, including setting labels and descriptions, must not contain control or bidirectional control characters.
- Declare at least one event permission, named action or page. You can combine them. List unique `permissions`; use `[]` or omit the list if your actions need no capabilities. With `http`, provide `network.hosts` with 1–16 distinct lowercase DNS names such as `api.telegram.org`, without scheme, wildcard, IP, path, port or trailing dot. Without `http`, omit `network`.

### Plugin pages

The [Game club example](https://github.com/dougmaitelli/Campfire/tree/master/plugins/examples/club)
adds a sidebar meetup calendar and a server tab for sending an invitation.

```sh
plugins/build.sh plugins/examples/club .cache/plugins/club.campfire-plugin
```

Declare `ui.pages` exactly when `pages` is nonempty. The [Game club manifest](https://github.com/dougmaitelli/Campfire/blob/master/plugins/examples/club/manifest.json)
also declares `servers.read` for the server tab and a manual `invite` action
that uses `notifications.send`.

Declare up to eight `pages`. Each needs a unique `id` following the [action ID rules](#named-actions),
a nonblank `name` up to 128 UTF-8 bytes, a `location` and an `entry` path to
bundled HTML, such as `ui/party.html`. Pages can share an entry.
A page-only package still needs a valid `plugin.wasm`; opening a
page does not execute the module. Without an event or action, omit `settings`
and request only `ui.pages` plus any of the three server reads below that a
server tab needs. Sidebar-only packages with no triggers can request only
`ui.pages`. Settings and secrets are for WebAssembly handlers, never pages.

Pages require the user's own browser session. API tokens and **View as** cannot open them.

- `sidebar` is visible to all signed-in users. It has no server context.
- `server` appears as a tab for viewers of assigned servers. Opening a tab
  neither grants access to the console stream nor authorizes manual actions.

Put final browser assets in `ui/`, not framework sources. Use up to 64 files,
4 MiB in total, at most 1 MiB per file and 256 KiB per HTML entry. Paths up
to 240 bytes use `/` and ASCII letters, digits, `_`, `-` and non-leading dots.
Every `.html` file must be declared. Use UTF-8 for HTML, JS, CSS and SVG.
The packager includes nested assets without adding directory entries.

Campfire resolves relative script, stylesheet, icon, image and font preload
references within `ui/` into data URLs. Use `.js`, `.mjs`, `.css`, `.png`,
`.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.svg`, `.woff`, `.woff2`, `.ttf`
or `.otf`. Each resolved document must fit 4 MiB. Bundle imports, fonts and
other dependencies inside JS and CSS rather than loading them at runtime.
Inline scripts and styles work. Use fragment links such as `<a href="#details">`
to jump within the page. Do not use external URLs, URL suffixes on bundled
assets, `srcset`, `<base>`, embedded frames or `http-equiv`.

Campfire supplies `window.campfire` before your scripts run. `campfire.page`
identifies the selected page (`id`, `name`, `location`, `plugin_id`).
On server tabs, the following calls use a private message channel:

- `await campfire.server.get()` returns a snapshot. `servers.read` adds
  `id`, `name` and `state` (`"unknown"` without a current observation);
  `servers.metrics` adds `metrics`; `servers.game_state` adds `game_state`
  with player counts and **all** custom fields. Unavailable metrics and game
  data are [omitted](#read-server-information). Concurrent reads share a
  request; Campfire reuses the result for one second after it completes.
- `await campfire.server.players()` returns the player count or `null` if
  missing from the snapshot. Without any supported read permission the read fails.
- Call `await campfire.actions.run("invite")` with a declared manual action ID
  within one second of a user click inside the page. Keyboard activation of
  a button also works. Each request needs a fresh click, even after cancellation.
  Campfire checks the user's access and asks for confirmation outside the frame.
  `true` means queued, not completed; `false` means cancelled.

Calls reject with `unavailable` or `rate_limited` on failure. Each page can
have eight requests in flight and send 16 requests per second. Campfire closes
the page on the 33rd message in a one-second window, counting both requests
and clicks. It also closes the page if startup or confirmation times out.
Never retry a timed-out action automatically: it may already have been accepted.

The panel selects the plugin, server and revision. The page cannot supply its
own target, read settings or secrets, or access an unrestricted panel API.
Pages run in opaque-origin sandboxed iframes. The container's content security
policy blocks remote scripts, fetches, nested network frames and form submissions.
The WebAssembly `http` permission does not grant browser network access.
Treat data shown in the page as visible to its audience, and never put
credentials in bundled assets.

### Named actions

Declare up to 32 `actions`. Each runs against one server assigned by an administrator. Actions do not subscribe to events or grant extra access to the host.

Give each action a stable, unique `id` matching `^[a-z][a-z0-9_-]{0,63}$`, a nonblank `name` (128 bytes) and an optional `description` (512 bytes). Include one or more `triggers`, without duplicates:

- `manual` lets anyone with `server.plugins.run` on an assigned server invoke the action directly. Use a clear description of its effects. This includes any external writes made with the installation's credentials. Campfire separately checks the caller's native permissions for power and backup requests.
- `schedule` lets an administrator create a one-off or recurring schedule. The optional `suggested_cron` is a five-field expression of up to 256 bytes, not a registration. Installing or enabling the plugin never creates schedules. The administrator chooses the timing and time zone.
- `webhook` lets a service send a [signed callback](/Campfire/api/administration/#plugin-webhooks). No additional permission or outbound `http` access is required.

With `manual` and `schedule`, administrators can also use **Run now** on the schedule. This is a `manual` invocation with a schedule ID. Unlike a direct manual action, it uses the plugin approver's permissions for [server operations](/Campfire/plugins/#server-actions).

The [backup digest manifest](https://github.com/dougmaitelli/Campfire/blob/master/plugins/examples/digest/manifest.json) combines both triggers with `events.backups`. Its [handler](https://github.com/dougmaitelli/Campfire/blob/master/plugins/examples/digest/main.go) uses `trigger.kind` to distinguish successful backups from `report` actions. It stores the latest event ID per server and posts it to ntfy.sh on request, without starting a backup.

```sh
plugins/build.sh plugins/examples/digest .cache/plugins/digest.campfire-plugin
```

Before using it live, reserve a private ntfy.sh topic, restrict read and write access and configure `topic` and the secret `token`. The example accepts a single topic of up to 64 ASCII letters, digits, underscores or hyphens, a token of up to 256 bytes and server IDs up to the 128-byte storage key limit. **Running the action sends server and backup identifiers to ntfy.sh.**

### Event selection

| Permission       | Category        | Event type                            | Fields in `data`                                               |
| ---------------- | --------------- | ------------------------------------- | -------------------------------------------------------------- |
| `events.power`   | `power`         | `server.<state>`, `server.restarted`  | `state`, `previous_state`                                      |
| `events.power`   | `power`         | `<action>.<result>`                   | `action`, `state`, `operation_id`                              |
| `events.backups` | `backup`        | `backup.<result>`, `restore.<result>` | `action`, `state`, `operation_id`, `backup_mode` (backup only) |
| `events.game`    | `game`          | Publisher-defined                     | Publisher-defined, without media                               |
| `events.alerts`  | `console_alert` | `console.alert`                       | `severity`, `phase` (no evidence or raw logs)                  |

Use exact types such as `server.running` or `restart.failed`, not wildcards.

- `<state>` is `running`, `stopped`, `exited`, `dead` or `paused`. `server.restarted` means the server was running in both samples but its start time changed.
- `<action>` is `start`, `stop`, `restart`, `kill`, `install`, `update`, `update_runtime` or `reinstall`.
- `<result>` is `succeeded`, `failed`, `interrupted` or `skipped`. For operation results, `data.state` contains this result, not the server's power state.

Omit `subscriptions` to receive all permitted categories. A nonempty list narrows delivery to the listed categories, each declared once and covered by its permission. Omit `rules` for all events in a category. Otherwise any one rule must match, and **all** conditions in that rule must match. An omitted or empty `type` matches any type; a supplied type matches exactly.

Nonempty event types and all field names must match `^[a-z][a-z0-9._-]{0,63}$`: up to 64 bytes, starting with a lowercase ASCII letter. Use up to 128 rules per category and 32 field tests per rule.

For example, `{"fields":{"state":"failed","operation_id":""}}` matches an event whose `data.state` is `failed` and whose `data.operation_id` exists. Field values are strings of up to 1,024 bytes compared case-insensitively against scalar text, including `"false"` and `"0"`.

### Settings

The optional `settings` array defines up to 32 fields. Give each a unique `key` matching `^[a-z][a-z0-9_]{0,63}$` and a `type`. Optional properties are `required` (boolean, enforced while enabled), `label` (128 bytes) and `description` (512 bytes).

```json
{ "key": "bot_token", "type": "secret", "label": "Bot token", "required": true }
```

All configured values are read as text: `string`, `secret`, `boolean` (`true` or `false`) or `integer` (signed decimal 64-bit). Each value must be nonblank UTF-8 without NUL and at most 4,096 bytes. A secret is protected at rest and hidden from panel readback, but the plugin **can read its plaintext**. Do not copy it to storage or expose it in error messages. Keep setting keys and types stable across releases and design storage formats to survive rollback.

## WebAssembly API v1

Any language can target this ABI. Export linear memory as `memory` and a function `handle() -> i32`. Do not include a start section. Each invocation receives fresh memory and no filesystem, environment, sockets, clock, database or other plugins' state. The only available imports are functions from module `campfire`. All arguments and results are `i32`; pointers are offsets in linear memory and lengths are **bytes**, not characters. Text is UTF-8 without a terminator.

| Import         | Arguments                                                             | Permission           |
| -------------- | --------------------------------------------------------------------- | -------------------- |
| `read`         | `keyPtr, keyLen, outPtr, outCap`                                      | Checked by key       |
| `put`          | `keyPtr, keyLen, valuePtr, valueLen`                                  | `storage`            |
| `notify`       | `titlePtr, titleLen, bodyPtr, bodyLen`                                | `notifications.send` |
| Server actions | None. See [server operations](#request-a-server-operation).           | Checked by operation |
| `header`       | `namePtr, nameLen, valuePtr, valueLen`                                | `http`               |
| `http`         | `method, urlPtr, urlLen, bodyPtr, bodyLen, outPtr, outCap, outLenPtr` | `http`               |

### Read input

`read` returns the full size, `-1` for missing or `-2` for invalid or denied access. If the size exceeds `outCap`, **nothing is written**. Pass a zero capacity to query a size, then check the result again after reading. Do not treat any returned length as usable until it fits the buffer.

| Key                                                                                        | Value                                                                                                                                                             |
| ------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `trigger.kind`                                                                             | `event`, `schedule`, `manual` or `webhook`. Read this before choosing event or action keys.                                                                       |
| `action.id`, `action.server_id`, `action.run_id`                                           | Action ID (64 bytes), assigned server and logical run IDs (up to 256 bytes each).                                                                                 |
| `action.schedule_id`                                                                       | Schedule ID (up to 256 bytes) for scheduled runs and **Run now** only.                                                                                            |
| `event`                                                                                    | JSON snapshot: `id`, `server_id`, `category`, `type`, `title`, optional `body`, `occurred_at` (Unix seconds), `data` (scalar fields) and optional `field_labels`. |
| `event.id`, `event.server_id`, `event.category`, `event.type`, `event.title`, `event.body` | Individual text fields, not JSON strings. IDs fit 256 bytes, title 1,024 and body 8,192.                                                                          |
| `setting.<key>`                                                                            | This installation's configured value for a declared key.                                                                                                          |
| `server.id`, `server.name`, `server.state`                                                 | Basic information about **only** the trigger's server, requiring `servers.read`.                                                                                  |
| `storage.<key>`                                                                            | Private bytes previously written with `put`, requiring `storage`.                                                                                                 |

Event inputs are unavailable on actions, and action inputs are unavailable on events. Reading a key outside its trigger, including `action.schedule_id` on a standalone manual run, returns `sdk.Invalid`. The same `handle` export and imports work for all triggers.

### Handle a webhook

To accept the [example callback](/Campfire/api/administration/#plugin-webhooks), include this entry in the `actions` array of the `community.deploy` manifest:

```json
{
  "id": "release",
  "name": "Process release",
  "triggers": ["webhook"]
}
```

When `trigger.kind` is `webhook`, read `action.id`, `action.server_id` and `action.run_id` as for other actions. Two additional keys are available:

- `webhook.body`: the original UTF-8 JSON bytes, up to 64 KiB. Validate the application's fields before acting. A valid signature does not validate the contents.
- `webhook.delivery_id`: the sender's delivery ID, up to 128 ASCII bytes. It is not the panel's run ID.

Campfire authenticates the sender before queuing the invocation. The administrator sets `_webhook_secret` on the installation. Do not declare it in `settings`; neither the key nor request headers are available to the plugin. The sender receives an asynchronous acknowledgement, not the return value of `handle`. Do not copy sensitive payloads into messages, storage or outbound requests.

### Read server information

Each permission below is independent of `servers.read` and applies only to the
trigger's server. A run reads one snapshot taken at the start of the attempt,
not at the time of the event. A retry may see newer values. These permissions
do not subscribe the plugin to events.

- `servers.metrics` grants `server.metrics`, a JSON object with `cpu_percent`
  (100 means one logical CPU), `memory_bytes` and `disk_bytes`. Measurements
  expire independently. Missing measurements are omitted, not reported as zero.
  When `disk_bytes` is present, `disk_accounting` identifies logical file sizes
  (`logical`, including older Sparks), filesystem project charges (`project`)
  or Btrfs referenced bytes (`qgroup`). This does not indicate quota enforcement.
- `servers.settings` grants `server.settings`, a JSON object with the configured
  `cpu_limit`, `memory_mb`, `disk_mb`, `restart_policy` and `game_integration`.
  This excludes variables, commands, credentials, addresses and port bindings.
- `servers.game_state` grants `server.game_state`, a JSON object containing the
  available `players`, `capacity` and `fields` from the [game integration](/Campfire/game-integrations/).
  Custom fields retain their JSON types, including lists. The same permission
  covers all three keys, including any personal information in custom fields.

For small guests, `server.game_state.players` and `server.game_state.capacity`
return individual decimal counts. `server.game_state.fields.<key>` returns one
JSON value, including quotes for strings. The entire suffix is the field name:
`server.game_state.fields.players` is distinct from the built-in count. For
example, `server.game_state.fields.game_version` reads a publisher-provided
version, not an image tag or a value inferred by Campfire.

```go
var count [7]byte
n := sdk.Read("server.game_state.players", count[:])
if n == sdk.Missing {
    return sdk.OK // No current reading, not necessarily an empty server.
}
if n <= 0 || n > len(count) {
    return sdk.Failed
}
// count[:n] contains the decimal player count, including "0".
```

A denied read returns `sdk.Invalid`. With permission, an unavailable snapshot
or missing field returns `sdk.Missing`. The basic `server.state` read instead
returns `unknown` if the current Spark has no fresh runtime observation.
Game state requires a running server, enabled integration, a connected Spark,
a fresh monitoring sample and a publication less than 60 seconds old. Neither
game state nor metrics trigger a new request to Spark.

### Store state

Successful writes and deletions take effect immediately. If the invocation later fails, Campfire discards staged notifications and server operations but does not roll back storage changes.

Pass `put` a **bare** key such as `last_backup`, not `storage.last_backup`. It returns `0` on success or `-1` on failure. Keys are nonempty UTF-8 without NUL, up to 128 bytes. A value may contain up to 64 KiB of binary data; length zero deletes it. Each installation has up to 1,024 keys and 10 MiB of value bytes. Storage is shared across that installation's authorized servers. Include a server identifier in your key design when separating state by server.

### Notify server viewers

Declare `notifications.send` alongside your event permission or named action.
For example, a handler subscribed to `backup.succeeded` can use:

```go
func announce() int32 {
    if !sdk.Notify("Backup complete", "A new restore point is available.") {
        return sdk.Failed
    }
    return sdk.OK
}
```

Call `sdk.Notify(title, body)` at most once per invocation. Use nonblank
UTF-8 plain text without control or bidirectional control characters: up to
128 bytes for the title and 1,024 for the body. Invalid input or a second
call returns `false` and fails the invocation. The `notify` import returns
`0` for a staged message or `-2` on rejection.

`true` means staged, not delivered. Campfire discards the message if the run
fails or retries. On success it checks the grant again and applies the
[inbox limits](/Campfire/plugins/#inbox-notifications). Suppressed messages
are not retried. Campfire adds the plugin ID and server name. Everyone with
server view access can see the message, so never include secrets or private
player data. No `http` permission or external service is needed.

### Request a server operation

Declare `servers.power` for all power controls or `servers.backup` for full backups. Neither grants the other or requires `servers.read`. The target is always the server that triggered this invocation.

Each operation has a dedicated function that takes no arguments. Campfire rejects packages that import operations without the required permission.

| SDK call                | WebAssembly import | Operation                                |
| ----------------------- | ------------------ | ---------------------------------------- |
| `sdk.StartServer()`     | `server_start`     | Start                                    |
| `sdk.StopServer()`      | `server_stop`      | Stop gracefully                          |
| `sdk.RestartServer()`   | `server_restart`   | Restart                                  |
| `sdk.ForceStopServer()` | `server_kill`      | Force stop, risking loss of unsaved data |
| `sdk.BackupServer()`    | `server_backup`    | Full backup without stopping the server  |

For example, after matching a dedicated backup action:

```go
if !sdk.BackupServer() {
    return sdk.Failed
}
return sdk.OK
```

Request at most one operation per invocation. A second call, even to a different operation, returns `-2` (`false`) and fails the invocation even if ignored.

`0` (`true`) means **staged**, not accepted. Campfire discards the request on failure or retry. On success it checks authorization. While an operation is pending and for five minutes after it finishes, Campfire blocks further plugin operations on that server, across all plugins, power controls and backups. Campfire never retries a dispatched operation. Check [plugin activity](/Campfire/plugins/#server-actions) for the decision and server **Activity** for the result. If you also subscribe to operation outcomes, filter them to avoid triggering another operation in response to your own.

### Send requests and report the outcome

`http` allows **up to five sequential HTTPS requests** per execution. A plugin can exchange credentials for a token and then use it to call an API. Each request must use an approved exact hostname on port 443. Private destinations and redirects are blocked. Each URL must fit 8,192 bytes.

All requests share the five-second execution deadline, **1 MiB total of request bodies** and **1 MiB total of response bodies**. Discarded responses and responses too large for the guest buffer count in full. Only a successful 2xx response permits another request. A rejected request or exhausted budget stops further requests even if the guest ignores the error.

| Method | SDK constant | ABI value | Request body                                  |
| ------ | ------------ | --------- | --------------------------------------------- |
| GET    | `sdk.GET`    | `1`       | None (`nil`); put query parameters in the URL |
| POST   | `sdk.POST`   | `2`       | Arbitrary bytes, including an empty body      |
| PUT    | `sdk.PUT`    | `3`       | Arbitrary bytes, including an empty body      |

Call `sdk.Header` before `sdk.HTTP` to set application headers such as `Authorization`, `Accept`, or `Content-Type`. The host does not infer a content type, encode the body, or check that it matches the declared type. Supply a concrete media type with optional parameters, for example `application/json`, `application/octet-stream`, or `multipart/form-data; boundary=example`. For multipart, construct the body with the matching boundary.

Headers apply **only to the next request**, even when the next destination is the same host. Set them again when needed. Each invocation accepts up to 32 headers and 16 KiB total across names and values. Names are case-insensitive HTTP tokens without underscores. Values must be valid UTF-8 HTTP field values without line breaks. `sdk.Header` returns `false` for duplicate names within a request, malformed or reserved headers and prevents further requests. The underlying `header` import returns `-1` for failure or `0` for success. Campfire reserves routing, proxy, forwarding, framing, connection and method-override headers, including `Host`, `Content-Length`, `Connection` and `Transfer-Encoding`. Use a dedicated secret setting for credentials; never embed keys in the package.

The return value is the HTTP status or `-1` on failure. On any HTTP status, `outLenPtr` receives the full response length as a little-endian 32-bit integer unless the pointer is zero. The host copies the response without a terminator only if it fits. `sdk.HTTP` returns the status and full response size. Pass `nil` as its last argument to discard the response.

```go
if !sdk.Header("Accept", "application/json") {
    return sdk.Failed
}
var data [4096]byte
status, n := sdk.HTTP(sdk.GET, "https://api.example.org/status", nil, data[:])
if status == 200 && n <= len(data) {
    // Process data[:n].
}
```

Return `sdk.OK` (`0`) on success, `sdk.Failed` (`1`) for a permanent failure or `sdk.Retry` (`2`) for a safe transient failure. Let Campfire [manage retries](/Campfire/plugins/#execution-and-recovery). Each attempt restarts `handle` with the same run ID, including when an administrator resets the three-attempt budget.

Network outcomes and prior writes take precedence over the return code:

- Before a write, HTTP 429, temporary DNS and connection failures, and 5xx responses to GET are retryable. Other rejected requests such as HTTP 401 are permanent failures.
- After a successful POST or PUT (including a token exchange) or storage write, a later failure, trap, timeout or `sdk.Retry` ends the run as **Failed** without replay.
- A redirect, a 5xx response or a lost response to a POST or PUT may mean the recipient processed the request. Campfire fails the run and blocks retries. An interruption during a request also fails closed if the panel restarts.

If the recipient supports idempotency keys, use the following identifiers. For multiple writes, include a stable step ID in each key.

- **Events:** combine `event.server_id` and `event.id`. IDs can repeat across servers. A game event recorded after the original expires gets a new plugin event ID even if the game reuses its ID.
- **Actions:** use `action.run_id`, which survives retries. A schedule ID identifies many runs, and direct actions have none.

Events over 64 KiB, attachments and new events when the installation already has 256 outstanding runs are skipped. Repeated failures can suspend the plugin.

### Runtime limits

Each invocation has 5 seconds, 32 MiB of linear memory, a call depth of 64, 256 reads, 32 storage writes and up to five HTTPS requests. Use numeric function signatures with at most 32 parameters and one result, no SIMD, and at most one bounded `funcref` table with up to 4,096 entries. Keep code within 256 KiB, each function body within 16 KiB and locals within 1,024 per function and 16,384 overall.

Use active data and element segments with `i32.const` offsets. The memory or table index must be zero, either implicit (flag `0`) or explicit (flag `2`). Element segments must use function indices, with at most 4,096 entries across all segments. Preview your final package even when it runs successfully in another WebAssembly engine.
