---
title: Plugin development
description: Build, package and test a sandboxed Campfire event handler with the v1 WebAssembly API and C SDK.
---

A plugin handles **one server event at a time** in the panel. It can read its settings, keep private state and make an HTTPS request to an approved destination. It cannot run commands, change servers, supply browser code or talk to Spark directly. No Campfire rebuild, Go imports or extra service is required.

## Build the Telegram example

The [C SDK](https://github.com/dougmaitelli/Campfire/tree/master/plugins/sdk) consists of `campfire.h` and `build.sh`. Copy the two files together to use them outside the repository. The [Telegram example](https://github.com/dougmaitelli/Campfire/tree/master/plugins/telegram) uses only this SDK.

With a POSIX shell, Clang with the wasm32 target, `wasm-ld` and Info-ZIP `zip`, run from the repository root:

```sh
plugins/sdk/build.sh plugins/telegram .cache/plugins/telegram.campfire-plugin
```

Alternatively, use Docker and Make to build with Clang and LLD 20.1.8 and Info-ZIP 3.0. Only the toolchain setup needs network access. The panel does not need Docker to run plugins.

```sh
make plugin-toolchain
mkdir -p .cache/plugins
docker run --rm --network none --user "$(id -u):$(id -g)" \
  -v "$PWD/plugins:/plugins:ro" -v "$PWD/.cache/plugins:/out" \
  campfire-plugin-toolchain:20.1.8 \
  /plugins/sdk/build.sh /plugins/telegram /out/telegram.campfire-plugin
```

To test the example as CI does, install Docker, Make, Node.js 24 or later, `unzip` and the Go version specified in `backend/go.mod`. Run:

```sh
make test-plugin-sdk
```

This builds a fresh temporary archive from the current C source and manifest with the Docker toolchain. Node.js tests the packaged module, then Campfire validates the same archive and runs it in the panel's WebAssembly sandbox. Both tests capture requests locally without real credentials or contact with Telegram.

To check reproducibility, build to two filenames with the same toolchain and compare them with `cmp`. The script strips debug metadata and fixes ZIP entry order, mode and timestamps. Keep your own code free of build dates and absolute paths.

The plugin requests `events.power`, `events.backups` and `http` for `api.telegram.org`. It calls `sendMessage` once per event with `[server_id] title` and the optional body, as plain text with link previews disabled. It limits the text to 4,096 UTF-8 bytes without splitting a character. The `bot_token` secret goes in the URL path, never the message; `chat_id` is a string for a signed numeric ID or `@channelusername`. Each setting must fit 256 bytes in this example. **Enabling the plugin in a panel makes real requests** for matching events. Use the local tests for offline development.

## Write a plugin

Create a directory with `manifest.json` and `plugin.c`. For example, this plugin stores the ID of the last successful backup it processes across the selected servers. It needs no network access.

```json
{
  "schema": 1,
  "id": "examples.backup",
  "name": "Last backup",
  "version": "1.0.0",
  "description": "Remember the last successful backup event.",
  "author": "Examples",
  "api_version": 1,
  "permissions": ["events.backups", "storage"],
  "subscriptions": [
    { "category": "backup", "rules": [{ "type": "backup.succeeded" }] }
  ]
}
```

```c
#include "campfire.h"

int handle(void) {
  char id[256];
  size_t n = cf_required(CF_LITERAL("event.id"), id, sizeof(id));
  if (!n) return CF_FAILED;
  return cf_put(CF_LITERAL("last_backup"), id, n) == 0 ? CF_OK : CF_FAILED;
}
```

`CF_LITERAL` expands a **string literal** into its pointer and byte length, excluding the terminator. For a pointer or a buffer, pass the actual length instead. `cf_required` returns zero for an empty, missing, invalid or oversized value. Use `cf_read` to distinguish these cases. The SDK builds `plugin.c` as freestanding C11, without libc or WASI.

Build with `plugins/sdk/build.sh SOURCE_DIR OUTPUT.campfire-plugin`. Have an administrator preview the package in **Plugins** to validate it against the panel's actual sandbox before installing. Installation alone does not run it. An administrator selects servers, supplies settings and approves capabilities and hosts before enabling it. New servers are not included automatically.

## Package and manifest

A `.campfire-plugin` is a ZIP with **nonempty regular files at the root**, no encryption, directories, duplicate entries or extra files. Both the archive and the total expanded size must fit 16 MiB.

| File            | Requirements                                                                                    |
| --------------- | ----------------------------------------------------------------------------------------------- |
| `manifest.json` | Required; UTF-8 JSON, at most 64 KiB. No duplicate or unknown fields, uppercase keys or `null`. |
| `plugin.wasm`   | Required; a wasm32 module implementing the API below.                                           |
| `icon.png`      | Optional; at most 1 MiB and 1,024 pixels on either axis.                                        |
| `LICENSE`       | Optional; UTF-8 text, at most 128 KiB.                                                          |

The SDK packages the optional files if present in the source directory. Never include credentials. The digest identifies the entire archive, not just its executable.

- Set `schema` and `api_version` to the number `1`. The package format, plugin API and Campfire release are versioned independently.
- Use a stable `id` of at most 128 bytes, with at least two dot-separated segments. Each begins with a lowercase ASCII letter and continues with lowercase letters, digits, `_` or `-`.
- Use a numeric `version` such as `1.2.10`. Each of the three parts has one to nine digits, no leading zeros except `0`, and no prerelease or build suffix. An update must keep the ID and increase the version.
- Supply a nonblank `name` (up to 128 bytes). The `author` (128 bytes) and `description` (1,024 bytes) are optional but recommended. Display text, including setting labels and descriptions, must not contain control or bidirectional control characters.
- List unique `permissions`, including at least one event permission. With `http`, provide `network.hosts` with 1–16 distinct lowercase DNS names such as `api.telegram.org`, without scheme, wildcard, IP, path, port or trailing dot. Without `http`, omit `network`.

### Event selection

| Permission       | Subscription category | Delivered events                                 |
| ---------------- | --------------------- | ------------------------------------------------ |
| `events.power`   | `power`               | Power state changes and server operation results |
| `events.backups` | `backup`              | Backup and restore results                       |
| `events.game`    | `game`                | Published game events, without media             |
| `events.alerts`  | `console_alert`       | Console alerts without evidence or raw logs      |

Omit `subscriptions` to receive all permitted categories. A nonempty list narrows delivery to the listed categories, each declared once and covered by its permission. Omit `rules` for all events in a category. Otherwise any one rule must match, and **all** conditions in that rule must match. An omitted or empty `type` matches any type; a supplied type matches exactly.

For example, `{"fields":{"state":"failed","operation_id":""}}` matches an event whose `data.state` is `failed` and whose `data.operation_id` exists. Field names are lowercase identifiers. Values are strings compared case-insensitively against scalar text, including `"false"` and `"0"`. Use up to 128 rules per category and 32 field tests per rule. A type can be up to 128 bytes, a field name 64 bytes and a field value 1,024 bytes.

### Settings

The optional `settings` array defines up to 32 fields. Give each a unique `key` matching `^[a-z][a-z0-9_]{0,63}$` and a `type`. Optional properties are `required` (boolean, checked before enabling), `label` (128 bytes) and `description` (512 bytes).

```json
{ "key": "bot_token", "type": "secret", "label": "Bot token", "required": true }
```

All configured values are read as text: `string`, `secret`, `boolean` (`true` or `false`) or `integer` (signed decimal 64-bit). Each value must be nonblank UTF-8 without NUL and at most 4,096 bytes. A secret is protected at rest and hidden from panel readback, but the plugin **can read its plaintext**. Do not copy it to storage or expose it in error messages. Keep setting keys and types stable across releases and design storage formats to survive rollback.

## WebAssembly API v1

Any language can target this ABI. Export linear memory as `memory` and a function `handle() -> i32`. Do not include a start section. Each invocation receives fresh memory and no filesystem, environment, sockets, clock, database or other plugins' state. The only available imports are functions from module `campfire`. All arguments and results are `i32`; pointers are offsets in linear memory and lengths are **bytes**, not characters. Text is UTF-8 without a terminator.

| Import   | Arguments                                                             | Permission     |
| -------- | --------------------------------------------------------------------- | -------------- |
| `read`   | `keyPtr, keyLen, outPtr, outCap`                                      | Checked by key |
| `put`    | `keyPtr, keyLen, valuePtr, valueLen`                                  | `storage`      |
| `header` | `namePtr, nameLen, valuePtr, valueLen`                                | `http`         |
| `http`   | `method, urlPtr, urlLen, bodyPtr, bodyLen, outPtr, outCap, outLenPtr` | `http`         |

### Read input

`read` returns the full size, `-1` for missing or `-2` for invalid or denied access. If the size exceeds `outCap`, **nothing is written**. Pass a zero capacity to query a size, then check the result again after reading. Do not treat any returned length as usable until it fits the buffer.

| Key                                                                                        | Value                                                                                                                                                             |
| ------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `event`                                                                                    | JSON snapshot: `id`, `server_id`, `category`, `type`, `title`, optional `body`, `occurred_at` (Unix seconds), `data` (scalar fields) and optional `field_labels`. |
| `event.id`, `event.server_id`, `event.category`, `event.type`, `event.title`, `event.body` | Individual text fields, not JSON strings. IDs fit 256 bytes, title 1,024 and body 8,192.                                                                          |
| `setting.<key>`                                                                            | This installation's configured value for a declared key.                                                                                                          |
| `server.id`, `server.name`, `server.state`                                                 | Basic information about **only** the event's server, requiring `servers.read`.                                                                                    |
| `storage.<key>`                                                                            | Private bytes previously written with `put`, requiring `storage`.                                                                                                 |

### Store state

Pass `put` a **bare** key such as `last_backup`, not `storage.last_backup`. It returns `0` on success or `-1` on failure. Keys are nonempty UTF-8 without NUL, up to 128 bytes. A value may contain up to 64 KiB of binary data; length zero deletes it. Each installation has up to 1,024 keys and 10 MiB of value bytes. Storage is shared across that installation's authorized servers. Include a server identifier in your key design when separating state by server.

### Send a request and report the outcome

`http` allows **one** HTTPS request per execution, not one per method. Use an approved exact hostname on port 443. Private destinations and redirects are blocked. The URL must fit 8,192 bytes; the request and response bodies are each limited to 1 MiB.

| Method | SDK constant | ABI value | Request body                                      |
| ------ | ------------ | --------- | ------------------------------------------------- |
| GET    | `CF_GET`     | `1`       | None (`NULL, 0`); put query parameters in the URL |
| POST   | `CF_POST`    | `2`       | Arbitrary bytes, including an empty body          |
| PUT    | `CF_PUT`     | `3`       | Arbitrary bytes, including an empty body          |

Call `cf_header` before `cf_http` to set application headers such as `Authorization`, `Accept`, or `Content-Type`. The host does not infer a content type, encode the body, or check that it matches the declared type. Supply a concrete media type with optional parameters, for example `application/json`, `application/octet-stream`, or `multipart/form-data; boundary=example`. For multipart, construct the body with the matching boundary.

Each invocation accepts up to 32 distinct headers and 16 KiB total across names and values. Names are case-insensitive HTTP tokens without underscores. Values must be valid UTF-8 HTTP field values without line breaks. Duplicate, malformed or reserved headers return `-1` and prevent the request; success returns `0`. Campfire reserves routing, proxy, forwarding, framing, connection and method-override headers, including `Host`, `Content-Length`, `Connection` and `Transfer-Encoding`. Use a dedicated secret setting for credentials; never embed keys in the package.

The return value is the HTTP status or `-1` on failure. On any HTTP status, `outLenPtr` receives the full response length as a little-endian 32-bit integer unless the pointer is zero. The host copies the response without a terminator only if it fits. Pass `NULL, 0, NULL` for the last three arguments to discard the response.

```c
if (cf_header(CF_LITERAL("Accept"), CF_LITERAL("application/json")) != 0)
  return CF_FAILED;
char data[4096];
size_t len;
int status = cf_http(CF_GET, CF_LITERAL("https://api.example.org/status"),
                     NULL, 0, data, sizeof(data), &len);
if (status == 200 && len <= sizeof(data)) {
  // Process exactly len bytes of data.
}
```

Return `CF_OK` (`0`) when complete, `CF_FAILED` (`1`) for a permanent failure or `CF_RETRY` (`2`) for a safe transient failure. The host controls retries; do not loop or resend yourself. A network outcome takes precedence over the return code:

- A successful 2xx send needs `CF_OK`. A trap, timeout or nonzero result after sending may leave delivery uncertain.
- HTTP 429 and temporary DNS resolution failures are retryable. Other rejected requests such as HTTP 401 are permanent failures.
- A 5xx response or a transport failure after sending may mean the recipient processed the request. Campfire records uncertain delivery for operator review rather than automatically sending again.

If the recipient supports idempotency keys, use **both** `event.server_id` and `event.id`. Event IDs are stable across retries but can repeat on different servers. A game event recorded after the original expires gets a new plugin event ID even if the game reuses its ID. For example, hash the UTF-8 bytes of a compact JSON array `[event.server_id, event.id]` with SHA-256 and use the hex digest as the key. Do not assume exactly-once delivery.

Events over 64 KiB, attachments and new events when the installation already has 256 outstanding runs are skipped. Repeated failures can suspend the plugin.

### Runtime limits

Each invocation has 5 seconds, 32 MiB of linear memory, a call depth of 64, 256 reads, 32 writes and one HTTP attempt. Use numeric function signatures with at most 32 parameters and one result, no SIMD, and at most one bounded `funcref` table with up to 4,096 entries. Keep code within 256 KiB, each function body within 16 KiB and locals within 1,024 per function and 16,384 overall. Use active data and element segments with constant offsets. Preview your final package even when it runs successfully in another WebAssembly engine.
