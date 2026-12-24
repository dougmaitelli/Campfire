---
title: Plugin manifest schema
description: Required and optional manifest.json fields, defaults, examples and validation rules for Campfire plugin packages.
---

Place `manifest.json` at the root of your [plugin package](/Campfire/plugin-development/#package-and-manifest). It identifies the plugin, describes its entry points and lists the permissions an administrator must approve. For help choosing capabilities, see [Plugin features](/Campfire/plugins/features/).

## Schema 1

Use a single UTF-8 JSON object of at most 64 KiB. Property names are case-sensitive. Campfire rejects unknown or duplicate keys, uppercase keys and `null` values, including in nested objects. Omit unused optional fields. All text limits below count UTF-8 bytes.

This complete manifest subscribes to successful backups and allows the handler to store the event ID, as in [Last backup](/Campfire/plugins/examples/#last-backup):

```json
{
  "schema": 1,
  "api_version": 1,
  "id": "example.my-plugin",
  "name": "Last backup",
  "version": "1.0.0",
  "update_url": "https://releases.example.org/latest/my-plugin.campfire-plugin",
  "permissions": ["events.backups", "storage"],
  "subscriptions": [
    { "category": "backup", "rules": [{ "type": "backup.succeeded" }] }
  ]
}
```

| Property        | Type    | Purpose                                                                                       |
| --------------- | ------- | --------------------------------------------------------------------------------------------- |
| `schema`        | integer | Required; package format version, currently `1`                                               |
| `api_version`   | integer | Required; [WebAssembly API](/Campfire/plugins/api/#webassembly-api-v1) version, currently `1` |
| `id`            | string  | Required; stable plugin identifier                                                            |
| `name`          | string  | Required; nonblank display name, at most 128 bytes                                            |
| `version`       | string  | Required; three-part numeric release                                                          |
| `author`        | string  | Optional; at most 128 bytes                                                                   |
| `update_url`    | string  | Optional; HTTPS address for the latest plugin package, at most 2,048 bytes                    |
| `description`   | string  | Optional; at most 1,024 bytes                                                                 |
| `permissions`   | array   | Unique permission names; defaults to no grants                                                |
| `network`       | object  | Allowed HTTPS hosts; required with `http`                                                     |
| `auth_provider` | object  | One OpenID Connect issuer; required with `auth.provider`                                      |
| `subscriptions` | array   | Event filters; defaults to all permitted events                                               |
| `actions`       | array   | Up to 32 named actions; none by default                                                       |
| `settings`      | array   | Up to 32 configuration fields; none by default                                                |
| `pages`         | array   | Up to eight bundled pages; none by default                                                    |

Declare at least one event permission, action, page or sign-in provider. Server assignments, actual setting values, credentials and schedules belong to the installation, not the package. The remaining examples are **top-level fragments**. Merge the relevant fields into one manifest, combining permissions into a single array.

## Identity and versions

- `id`: at most 128 bytes, with at least two dot-separated segments. Each begins with a lowercase ASCII letter and continues with lowercase letters, digits, `_` or `-`.
- `version`: three dot-separated numbers, each one to nine digits, without leading zeros except `0`. No prerelease or build suffixes. Updates keep the same ID and increase the version numerically: `1.2.10` follows `1.2.9`.
- Display text, including names, author, descriptions and setting labels, cannot contain control or bidirectional control characters.

The plugin release, package schema, plugin API and Campfire release are versioned independently.

### Update URL

Use `update_url` to tell administrators where to find the latest `.campfire-plugin` package. Use HTTPS on port 443 with a lowercase DNS hostname. Do not include credentials, whitespace, fragments or IP addresses. The URL is visible in package previews and the installed plugin's overview, so never put secrets in it.

Point directly to a public `.campfire-plugin` ZIP, not a release page or JSON feed. Campfire downloads the archive for [manual or opted-in daily checks](/Campfire/plugins/#check-for-updates). It validates HTTPS redirects and rejects private destinations. This does not grant the plugin access to the host.

Serve a stable archive for each version. Campfire compares numeric versions for the same plugin ID and verifies the package digest again at review. If an update or rollback changes the URL, automatic checks turn off until an administrator opts in again.

## Permissions and network

```json
{
  "permissions": ["events.power", "http"],
  "network": { "hosts": ["notify.example.org"] }
}
```

Use only these [permission names](/Campfire/plugins/#what-approval-grants), without duplicates:

| Capability  | Permissions                                                                 |
| ----------- | --------------------------------------------------------------------------- |
| Events      | `events.power`, `events.backups`, `events.game`, `events.alerts`            |
| Server data | `servers.read`, `servers.metrics`, `servers.game_state`, `servers.settings` |
| Operations  | `servers.power`, `servers.backup`                                           |
| Other       | `storage`, `notifications.send`, `http`, `ui.pages`, `auth.provider`        |

An action that needs no capabilities can omit `permissions` or use `[]`. With `http`, supply 1–16 distinct lowercase DNS names in `network.hosts`. Each must contain a dot. Do not include a scheme, wildcard, IP address, port, path, trailing dot or `.localhost` suffix. Without `http`, omit `network`. Host approval does not bypass [request restrictions](/Campfire/plugins/api/#send-requests-and-report-the-outcome).

## Sign-in provider

```json
{
  "permissions": ["auth.provider"],
  "auth_provider": { "issuer": "https://accounts.example.org/realms/club" }
}
```

Declare both fields together. The plugin name labels the provider. Use an HTTPS
issuer (up to 2,015 bytes) with a lowercase public DNS name and optionally path
segments made of letters, digits, `.`, `_`, `~` or `-`. DNS labels beginning
with `xn--` are not supported. Omit credentials, ports,
empty segments, `.` or `..` segments, trailing slashes, queries and fragments.
Discovery, authorization, token and signing key URLs must use the issuer's HTTPS
origin without query parameters. Campfire rejects non-public addresses and does
not follow back-channel redirects.

The [administrator supplies the client credentials](/Campfire/plugins/#sign-in-providers).
Do not declare `_auth_client_id` or `_auth_client_secret` as settings. The
normal package and module requirements still apply, but the panel handles
sign-in without calling the guest or granting it `http` access.

## Subscriptions

This filter selects `backup.succeeded` only when `data.backup_mode` is `savedata`. Full backups and restores don't trigger the handler.

```json
{
  "permissions": ["events.backups"],
  "subscriptions": [
    {
      "category": "backup",
      "rules": [
        {
          "type": "backup.succeeded",
          "fields": { "backup_mode": "savedata" }
        }
      ]
    }
  ]
}
```

| Property         | Rules                                                                                                                                                                           |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `category`       | Required string: `power`, `backup`, `game` or `console_alert`. Each category must be unique and covered by its [event permission](/Campfire/plugins/features/#event-selection). |
| `rules`          | Optional array of up to 128 rules. Empty or omitted matches every event in the category.                                                                                        |
| `rules[].type`   | Optional exact event type. Empty or omitted matches any type.                                                                                                                   |
| `rules[].fields` | Optional object of up to 32 field names mapped to strings of at most 1,024 bytes each, without NUL.                                                                             |

Omitting `subscriptions` or setting it to `[]` accepts every permitted category. A nonempty list limits delivery to the listed categories. Any rule may match, but all conditions within that rule must match.

Nonempty event types and field names must match `^[a-z][a-z0-9._-]{0,63}$`. Use field names from the event's `data` object without the `data.` prefix. Field values compare case-insensitively against scalar text. An empty string tests for a scalar field's presence.

## Actions

```json
{
  "actions": [
    {
      "id": "report",
      "name": "Send report",
      "triggers": ["manual", "schedule"],
      "suggested_cron": "0 8 * * *"
    }
  ]
}
```

| Property         | Rules                                                                                               |
| ---------------- | --------------------------------------------------------------------------------------------------- |
| `id`             | Required, unique among actions. Match `^[a-z][a-z0-9_-]{0,63}$`.                                    |
| `name`           | Required, nonblank string up to 128 bytes.                                                          |
| `description`    | Optional string up to 512 bytes.                                                                    |
| `triggers`       | Required array with one or more distinct values: `manual`, `schedule`, `webhook`.                   |
| `suggested_cron` | Optional with `schedule` only. A five-field cron string up to 256 bytes with a possible occurrence. |

A suggestion does not create a schedule. See [Named actions](/Campfire/plugins/features/#named-actions) for invocation and authorization rules.

## Settings

```json
{
  "settings": [
    {
      "key": "bot_token",
      "type": "secret",
      "label": "Bot token",
      "required": true
    }
  ]
}
```

| Property      | Rules                                                                                               |
| ------------- | --------------------------------------------------------------------------------------------------- |
| `key`         | Required, unique among settings. Match `^[a-z][a-z0-9_]{0,63}$`.                                    |
| `type`        | Required: `string`, `secret`, `boolean` or `integer`.                                               |
| `label`       | Optional string up to 128 bytes.                                                                    |
| `description` | Optional string up to 512 bytes.                                                                    |
| `required`    | Optional boolean, defaults to `false`. When true, the installation must have a value while enabled. |

Define the field, not its value. See [Settings](/Campfire/plugins/features/#settings) for input validation and secret handling. Do not declare the panel-managed webhook signing secret.

## Pages

```json
{
  "permissions": ["ui.pages", "servers.read"],
  "pages": [
    {
      "id": "status",
      "name": "Server status",
      "location": "server",
      "entry": "ui/status.html"
    }
  ]
}
```

Each page requires all four string fields:

| Property   | Rules                                                          |
| ---------- | -------------------------------------------------------------- |
| `id`       | Unique among pages. Match `^[a-z][a-z0-9_-]{0,63}$`.           |
| `name`     | Nonblank, at most 128 bytes.                                   |
| `location` | `sidebar` or `server`.                                         |
| `entry`    | Path to a bundled `.html` file under `ui/`, at most 240 bytes. |

Declare `ui.pages` exactly when `pages` is nonempty. Multiple pages may share an entry. Every HTML file must be an entry and every entry must exist in the archive. See [Plugin pages](/Campfire/plugins/features/#plugin-pages) for asset and isolation rules.

Without an event permission or action, omit `settings`. A sidebar-only plugin can request only `ui.pages`. A page-only plugin with a server tab may also request `servers.read`, `servers.metrics` and `servers.game_state`. The package still needs a valid `plugin.wasm`.
