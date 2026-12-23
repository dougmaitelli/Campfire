---
title: Plugin API
description: Use Campfire's browser API, TinyGo SDK and WebAssembly API v1 to read inputs, perform operations and report results.
---

Use the [browser API](#browser-api) from a bundled page and the [WebAssembly API](#webassembly-api-v1) from an event or action handler. They run in separate sandboxes. A page cannot call WebAssembly imports or read plugin secrets.

Use [Plugin features](/Campfire/plugins/features/) to choose permissions and triggers, the [manifest schema](/Campfire/plugins/manifest/) to declare them and [Plugin development](/Campfire/plugin-development/) to build and test the package.

## Browser API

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

Calls reject with an `Error` object. Check `error.message` for `unavailable`
or `rate_limited`, as in the [Game club example](https://github.com/dougmaitelli/Campfire/blob/master/plugins/examples/club/ui/party.html).

Each page can have eight requests in flight and send 16 requests per second. Campfire closes
the page on the 33rd message in a one-second window, counting both requests
and clicks. It also closes the page if startup or confirmation times out.
Never retry a timed-out action automatically: it may already have been accepted.

The panel selects the plugin, server and revision. See [Plugin pages](/Campfire/plugins/features/#plugin-pages) for page locations, asset requirements and isolation rules.

## WebAssembly API v1

The [TinyGo SDK](https://github.com/dougmaitelli/Campfire/tree/master/plugins/sdk) wraps the imports below. In your exported `handle`, call `sdk.Run(handler)` with a `func() int32`. Use [`sdk.Read`](#read-input) to check `trigger.kind` before reading event or action fields. Return a [handler result](#handler-results-and-retries) from your function.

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

`sdk.Read(key, out)` and the `read` import return the full byte count, `sdk.Missing` (`-1`) for a missing value or `sdk.Invalid` (`-2`) for an invalid or denied read. To query the size, pass `nil` for `out` or set `outCap` to zero. If the value doesn't fit, **nothing is written**. On every read, check that the result is nonnegative and fits the buffer before using it (`0 <= n && n <= len(out)` in TinyGo).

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

For a [webhook action](/Campfire/plugins/features/#webhooks), `trigger.kind` is `webhook`. Read `action.id`, `action.server_id` and `action.run_id` as for other actions. Two additional keys are available:

- `webhook.body`: the original UTF-8 JSON bytes, up to 64 KiB. Validate the application's fields before acting. A valid signature does not validate the contents.
- `webhook.delivery_id`: the sender's delivery ID, up to 128 ASCII bytes. It is not the panel's run ID.

The handler cannot read the signing secret or request headers. Do not copy sensitive payloads into messages, storage or outbound requests.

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

`sdk.Put(key, value)` returns a boolean. Pass `nil` as the value to delete a key.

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

### Handler results and retries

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
