---
title: Ember schema
description: Native Ember fields, examples, defaults, and validation rules.
---

This reference describes the current native Ember schema for authoring game definitions.
For creating, importing, and updating definitions in the panel, see [Embers](/Campfire/embers/).

## Native schema

Definitions can be JSON or YAML, up to 1 MiB. Readers normalize supported inputs
to the current model before presenting them in the panel or editor. Reading does
not rewrite stored data; saving persists the normalized current definition.

JSON property names are case-sensitive:
`artUrl` and `updateUrl` use camel case; other compound names use underscores.

This small definition runs a diagnostic process rather than a real game:

```json
{
  "schema": 2,
  "name": "Example server",
  "description": "A minimal Ember for checking startup and console output.",
  "images": { "Alpine": "alpine:3.22" },
  "startup": "echo Ready; exec sleep 3600",
  "startup_shell": "sh",
  "work_dir": "/data",
  "user": "1000:1000",
  "variables": [],
  "stop": "^SIGTERM",
  "ready": "Ready"
}
```

The examples below are **top-level fragments**, not complete definitions. Merge
relevant fields into one Ember; do not combine mutually exclusive alternatives.

| Property           | Type    | Purpose                                                                   |
| ------------------ | ------- | ------------------------------------------------------------------------- |
| `schema`           | integer | Required; `2`                                                             |
| `name`             | string  | Required display name                                                     |
| `description`      | string  | Description; empty if omitted                                             |
| `artUrl`           | string  | Optional artwork URL or panel asset path                                  |
| `updateUrl`        | string  | Optional definition update source                                         |
| `id`, `revision`   | string  | Panel-managed identity and content revision                               |
| `origin`           | object  | Optional import attribution and compatibility notes                       |
| `images`           | object  | Required map of 1–32 image labels to container references                 |
| `startup`          | string  | One startup command; alternative to `startup_commands`                    |
| `startup_commands` | object  | Named startup alternatives; cannot accompany a nonempty `startup`         |
| `startup_mode`     | string  | `direct` (default) or `image`                                             |
| `startup_shell`    | string  | `sh` (default), `bash`, or `ash`                                          |
| `work_dir`         | string  | Required absolute container working directory                             |
| `user`             | string  | Required numeric non-root `UID` or `UID:GID`                              |
| `variables`        | array   | Up to 128 variable definitions; empty if omitted                          |
| `installer`        | object  | Optional script installer or managed SteamCMD installer                   |
| `console_commands` | boolean | Whether the game accepts interactive console commands; defaults to `true` |
| `stop`             | string  | Console command or signal notation; image default if omitted              |
| `ready`            | string  | Simple readiness marker; alternative to `readiness`                       |
| `readiness`        | object  | Structured readiness matchers                                             |
| `log_alerts`       | array   | Actionable error rules                                                    |
| `configs`          | array   | Configuration-file replacements                                           |
| `required_ports`   | array   | Container port requirements                                               |
| `savedata_paths`   | array   | Paths included in save-data backups                                       |

Ownership, memberships, Spark placement, resource budgets, host port assignments,
schedules, and backup storage/retention are server settings, not Ember properties.
Game-state publishing requires a compatible [game integration](/Campfire/game-integrations/),
not an additional Ember schema field.

## Identity and metadata

```json
{
  "schema": 2,
  "name": "My game",
  "description": "Dedicated server definition",
  "artUrl": "https://example.com/game.png",
  "updateUrl": "https://example.com/ember.json"
}
```

| Property      | Rules                                                                                                                   |
| ------------- | ----------------------------------------------------------------------------------------------------------------------- |
| `name`        | Nonblank, at most 120 bytes                                                                                             |
| `description` | Descriptive text; does not affect execution                                                                             |
| `artUrl`      | HTTPS URL or absolute panel asset path, at most 2,048 bytes; no embedded credentials, whitespace, or control characters |
| `updateUrl`   | Public HTTPS definition source used by the update workflow                                                              |
| `id`          | Assigned when importing; omit when authoring a new definition                                                           |
| `revision`    | Computed by Campfire from definition content; omit when authoring                                                       |

Converted definitions may contain `origin`:

```json
{
  "origin": {
    "format": "PTDL_v2",
    "author": "Example author",
    "update_url": "https://example.com/egg.json",
    "warnings": ["Review the imported port mappings."]
  }
}
```

`format`, `author`, and `update_url` are strings; `warnings` is an array of strings.
This is provenance, not runtime configuration. The update workflow prefers
`updateUrl`, falling back to `origin.update_url`. Importing from a URL records that
source as the update URL. See [definition updates](/Campfire/embers/#definition-updates).

## Images and startup

```json
{
  "images": {
    "Java 21": "eclipse-temurin:21-jre",
    "Java 25": "eclipse-temurin:25-jre"
  },
  "startup": "java -Xmx{{SERVER_MEMORY}}M -jar {{SERVER_JAR}} nogui",
  "startup_shell": "sh",
  "work_dir": "/data",
  "user": "1000:1000"
}
```

| Property        | Rules                                                                                                               |
| --------------- | ------------------------------------------------------------------------------------------------------------------- |
| `images`        | From 1 to 32 label-to-image pairs; references must be nonempty, contain no whitespace/nulls, and not begin with `-` |
| `startup`       | Command template; referenced variables must be declared or built in                                                 |
| `startup_mode`  | Both modes preserve `ENTRYPOINT`. `direct` replaces `CMD` with shell arguments; `image` keeps `CMD`.                |
| `startup_shell` | Direct mode only: `sh`, `bash`, or `ash`; must exist in the selected image                                          |
| `work_dir`      | Absolute container path; no comma, newline, or null character                                                       |
| `user`          | Positive numeric UID, optionally followed by a numeric GID; root UID is not allowed                                 |

The example requires a `SERVER_JAR` variable. The selected image must contain the
runtime and shell, and the game files must be installed separately.

For multiple choices, replace `startup` with `startup_commands`:

```json
{
  "startup_commands": {
    "Normal": "java -jar {{SERVER_JAR}} nogui",
    "Diagnostics": "java -verbose:gc -jar {{SERVER_JAR}} nogui"
  }
}
```

Use at most 32 named commands. Names must be nonblank, at most 120 bytes, and have
no line breaks or nulls; commands must be nonblank. Servers select a command by
name; a single choice can be selected automatically. A nonempty `startup` and
`startup_commands` cannot coexist. Server-specific overrides are configured under
[Servers](/Campfire/servers/#edit-a-server), not in the shared definition.

### Placeholders

Use `{{NAME}}` for a declared variable or built-in environment value. Unknown
startup placeholders are rejected. The same rules apply to a selected command
and a server override.

- **Direct** (`direct`, the native default): Spark preserves the image's
  `ENTRYPOINT` and replaces `CMD` with `startup_shell`, `-c`, and the command.
  If the image has an entrypoint, it must run the supplied command and arguments.
  Spark converts `{{NAME}}` to `${NAME}` rather than inserting the value into
  the command. The shell expands the reference, so quote it when the value must
  stay a single argument.
- **Image launcher** (`image`, the default for new Egg imports): Spark sets
  `STARTUP` to the template with `{{NAME}}` intact. It preserves the image's
  `ENTRYPOINT` and `CMD` and appends no shell arguments. Use a trusted launcher
  that understands this template syntax.

Startup mode does not change install scripts or configuration-file rendering.

Campfire supplies these reserved environment values as strings. Do not redeclare
their names or `STARTUP` as Ember variables.

| Built-in         | Meaning and units                                                                                                     |
| ---------------- | --------------------------------------------------------------------------------------------------------------------- |
| `SERVER_PORT`    | Mapped primary or first mapped container port. Without mappings: primary, then first declared, then empty.            |
| `SERVER_IP`      | Container listen address, `0.0.0.0`; not the Spark's public game address.                                             |
| `SERVER_MEMORY`  | Configured memory limit in MiB, without a suffix; for example, `2048`.                                                |
| `SERVER_CPU`     | Configured CPU allocation as a percentage of one core: `100` is one core and `250` is 2.5 cores.                      |
| `SERVER_THREADS` | Empty; Campfire does not assign a CPU-thread list.                                                                    |
| `SERVER_DISK`    | Configured game-data disk limit in MiB, without a suffix; `0` means no configured limit. This is not free disk space. |
| `SERVER_SWAP`    | `0`; additional container swap is disabled.                                                                           |

For example, `-Xmx{{SERVER_MEMORY}}M` appends the unit expected by Java. Resource
values describe configuration, not live CPU or memory usage.

## Installer

**SteamCMD:** For an anonymously downloadable Linux dedicated server, set
`"installer": { "type": "steamcmd", "app_id": 896660 }`. Use the dedicated server
tool's Steam App ID (a positive 32-bit unsigned integer), not the retail game ID.
Do not specify `image`, `entrypoint` or `script` in this installer. The Ember
still needs a **runtime** image and startup command.

For the [vanilla Valheim example](https://github.com/dougmaitelli/Campfire/blob/master/config/embers/valheim-steamcmd.json),
set `PASSWORD` under **Variables** when [creating the server](/Campfire/first-server/#2-create-the-server).
It requires at least five characters and is not private. Use a game-only password;
do not embed credentials in the Ember.

A Linux x86-64 Spark must advertise `server.install.steamcmd.v2`. It runs
Campfire's managed installer (`steamcmd:latest`) in a disposable container;
only game data (including the Steam app manifest) persists. The game container
doesn't need SteamCMD. Campfire does not run the managed installer on start or
restart. An image launcher may still run its own updater. Disable that updater
or choose a runtime designed for direct startup.

[Importing an Egg](/Campfire/embers/#conversion-behavior) converts a supported
installation script to a custom script installer, even if the script invokes
SteamCMD. To use managed SteamCMD instead, explicitly replace the `installer`
object after reviewing any other setup the script performs.

To install Windows game files on the same Linux Spark, set
`"installer": { "type": "steamcmd", "app_id": 1829350, "platform": "windows" }`.
The Ember must provide a compatible Wine or Proton runtime; the option selects
the download, not the host OS. Omit `platform` (or use `"linux"`) for Linux
depots. Both platforms support public-build checks and manual updates. Private
branches, credentials and mods are not supported by this installer.

Spark checks running servers against Steam’s public branch without stopping the game or downloading files. [Updating game files](/Campfire/servers/#update-game-files) changes the installation, not the Ember definition, and leaves the server stopped.

**Custom script:** Existing script definitions keep their original form:

```json
{
  "installer": {
    "image": "alpine:3.22",
    "entrypoint": "/bin/sh",
    "script": "#!/bin/sh\nset -eu\nmkdir -p /mnt/server/world\n"
  }
}
```

| Property     | Type and rules                                             |
| ------------ | ---------------------------------------------------------- |
| `image`      | Container image reference, validated like a runtime image  |
| `entrypoint` | `sh`, `bash`, `ash`, `/bin/sh`, `/bin/bash`, or `/bin/ash` |
| `script`     | Shell script text executed by the chosen entrypoint        |

The installer uses its own image, independently of the runtime image. Its shell
must exist in that image. Game files are installed into `/mnt/server`. Omitting
`installer` means the definition supplies no installation script; importing an
Ember never runs installation or accepts a game's EULA. Treat scripts as executable
code and use trusted sources.

## Variables and validation

```json
{
  "variables": [
    {
      "name": "SERVER_JAR",
      "default": "server.jar",
      "required": true,
      "editable": true,
      "hidden": false,
      "pattern": "^[A-Za-z0-9_.-]+\\.jar$",
      "validation": { "type": "string", "min_length": 1, "max_length": 128 }
    },
    {
      "name": "MAX_PLAYERS",
      "default": "20",
      "required": true,
      "editable": true,
      "validation": { "type": "integer", "min": 1, "max": 100 }
    },
    {
      "name": "ENABLE_PVP",
      "default": "0",
      "editable": true,
      "validation": { "type": "boolean" }
    }
  ]
}
```

| Variable property | Type    | Rules / omitted value                                                                    |
| ----------------- | ------- | ---------------------------------------------------------------------------------------- |
| `name`            | string  | Unique, matching `^[A-Z][A-Z0-9_]*$`; reserved names are forbidden                       |
| `default`         | string  | Default value, including numeric and boolean values; empty if omitted                    |
| `required`        | boolean | Reject empty values; defaults to `false`                                                 |
| `editable`        | boolean | Allow per-server edits; defaults to `false`, fixing the value to its default             |
| `hidden`          | boolean | Hide from ordinary server forms; defaults to `false`                                     |
| `pattern`         | string  | Optional Go/RE2-compatible regex, at most 512 bytes; use anchors for a whole-value match |
| `validation`      | object  | Optional typed constraints below                                                         |

Values are strings in the environment, even when validation checks numeric or
boolean content. Values must be valid UTF-8, at most 8,192 bytes, with no nulls.
Hidden values are still supplied to the game and can be included in portable
backups; hiding a field is not encryption.

| Validation property        | Type             | Meaning                                                                               |
| -------------------------- | ---------------- | ------------------------------------------------------------------------------------- |
| `type`                     | string           | Required within `validation`: `string`, `integer`, `numeric`, or `boolean`            |
| `format`                   | string           | Optional `url`, valid only for string variables                                       |
| `nullable`                 | boolean          | Allow an empty, non-required value to bypass pattern/type checks; defaults to `false` |
| `min`, `max`               | number           | Numeric bounds for `integer` or `numeric`                                             |
| `min_length`, `max_length` | integer          | String-length bounds measured in Unicode characters                                   |
| `choices`                  | array of strings | Up to 128 exact values per variable; empty/omitted means unrestricted                 |

Boolean values are the strings `"0"` and `"1"`.
Integer values must fit a signed 64-bit integer. URL values must be absolute URLs
with a host; empty optional URLs remain allowed subject to other constraints.
Bounds must be consistent, and `required` takes precedence over `nullable`.

## Required ports

```json
{
  "required_ports": [
    {
      "container": 25565,
      "protocol": "tcp",
      "description": "Game connections",
      "primary": true
    },
    { "container": 25565, "protocol": "udp", "description": "Query traffic" }
  ]
}
```

Each entry specifies a `container` integer from 1–65535, a `protocol` of `tcp` or
`udp`, and an optional `description` of at most 80 bytes without control
characters. Declare each protocol separately when both are needed.

An Ember may declare up to 128 ports. At most one entry may have `primary: true`;
a primary port is optional. Each server can publish up to 32 ports. Remove any
mapping rows it does not need.

Startup, configuration files, and the container environment use the same
`SERVER_PORT`. When the server publishes ports, this is the Ember primary if its
container number and protocol are mapped, otherwise the first mapped **container**
port. Without mappings, it is the primary, otherwise the first declared container
port. With no declarations or mappings it is empty.
Only an explicit primary is considered for public address inference. A primary
may exist without published mappings; in that case it still supplies the
container-side value but cannot derive a public address. The matching published
host port is used with a Spark default public host for connection addresses.

These are container requirements. Each server reserves host ports from its Spark's
allocations; the definition neither opens firewalls nor configures forwarding.

## Configuration files

```json
{
  "configs": [
    {
      "path": "server.properties",
      "parser": "properties",
      "create": true,
      "values": {
        "server-port": "{{SERVER_PORT}}",
        "max-players": "{{MAX_PLAYERS}}"
      }
    },
    {
      "path": "settings.json",
      "parser": "json",
      "create": true,
      "values": { "network.port": "{{SERVER_PORT}}" }
    }
  ]
}
```

| Property | Type    | Meaning                                                                              |
| -------- | ------- | ------------------------------------------------------------------------------------ |
| `path`   | string  | Contained relative file path; no absolute path, `..` component, backslash, or null   |
| `parser` | string  | One of the parsers below                                                             |
| `values` | object  | Replacement selectors mapped to strings, optionally containing variable placeholders |
| `create` | boolean | Create a missing file and parent directories; defaults to `false`                    |

| Parser         | Selector syntax                                                                                                            |
| -------------- | -------------------------------------------------------------------------------------------------------------------------- |
| `properties`   | Property name, such as `server-port`                                                                                       |
| `json`, `yaml` | Dot-separated keys, numeric array indices, and whole-component `*` wildcards, such as `servers.0.port` or `servers.*.port` |
| `ini`          | `key`, `section.key`, or `[section.with.dots].key`                                                                         |
| `file`         | Line prefix to match; the replacement supplies the line text                                                               |

Selectors must be nonempty, at most 1,024 bytes, and contain no control characters.
JSON/YAML selectors have at most 32 components and do not support bracket-array
syntax or partial-component wildcards. Properties replacements cannot contain
line breaks; INI and plain-file replacements must be single lines without nulls.
Parsing and rewriting can normalize formatting.

### Configuration value types

JSON/YAML replacements preserve an existing string's type, even when the text
looks numeric or boolean. Existing numbers and booleans keep their type when the
replacement converts successfully; otherwise the replacement becomes text.

For missing keys, `true`/`false` become booleans and valid JSON numbers become
numbers. Other values remain strings, including leading-zero values such as
`001`. Large integer literals retain precision. Wildcards evaluate each matched
value separately. To always write a variable as a string, use `{{string:NAME}}`
as the entire replacement value. For example, `"userGroups.0.password":
"{{string:PLAYER_PASSWORD}}"` writes `123` as `"123"`, even for a missing key.
This syntax applies only to JSON and YAML config values. Unknown variable names
in these placeholders are rejected; a known variable may have an empty value.

## Readiness and shutdown

```json
{
  "readiness": {
    "any": [
      { "value": "Server ready", "ignore_case": true },
      { "value": "Listening on port [0-9]+", "regex": true }
    ]
  },
  "stop": "stop"
}
```

| Property              | Rules                                                                       |
| --------------------- | --------------------------------------------------------------------------- |
| `ready`               | Simple text marker; omit when using `readiness`                             |
| `readiness.any`       | 1–16 alternative matchers; any match signals readiness                      |
| Matcher `value`       | 1–512 bytes; no variable placeholders                                       |
| Matcher `regex`       | Treat value as a RE2-compatible regex; defaults to `false`                  |
| Matcher `ignore_case` | Case-insensitive matching; defaults to `false`                              |
| `stop`                | One line, at most 1,024 bytes, with no null; supports variable placeholders |

Literal matchers use substring matching, and terminal color codes are ignored.
Use either `"ready": "Server ready"` or the structured `readiness` object, not both.
Readiness recognizes log output; it is not a game-port health probe.

A `stop` value such as `stop` or `quit` is a console command. Signal notation starts
with `^`: `^C` means SIGINT, and `^SIGTERM` or `^TERM` select SIGTERM. Supported
Linux signal names are validated; arbitrary caret-prefixed commands are rejected.
Omitting `stop` uses the image's default stop behavior.

### Interactive console commands

Set `console_commands: false` for games that do not accept interactive
console input. The console output remains available, but the terminal command input
is hidden and command requests (including scheduled commands) are rejected. Users
also need console write permission to see the input when commands are supported.

Omitting `console_commands` defaults to `true`. Converted Pterodactyl/Pelican Eggs
also default to enabled because they do not declare this capability. This setting
does not change the configured `stop` behavior; use an appropriate signal or
Docker stop for games without command input.

## Actionable console errors

```json
{
  "log_alerts": [
    {
      "title": "Minecraft EULA requires acceptance",
      "message": "Read the EULA. If you agree, set eula=true in eula.txt and restart.",
      "severity": "error",
      "phase": "runtime",
      "any": [
        { "value": "You need to agree to the EULA", "ignore_case": true }
      ],
      "action": { "type": "open_file", "path": "eula.txt" }
    }
  ]
}
```

| Rule property | Rules                                                              |
| ------------- | ------------------------------------------------------------------ |
| `title`       | Nonblank, 1–120 bytes, no control characters                       |
| `message`     | Nonblank guidance, 1–2,048 bytes, no nulls                         |
| `severity`    | `error` or `warning`                                               |
| `phase`       | `runtime` or `installation`; omitted/empty monitors both           |
| `any`         | 1–16 alternative matchers with `value`, `regex`, and `ignore_case` |
| `action`      | Optional navigation action below                                   |

Alert matcher values are 1–512 bytes on one line without nulls. They use the same
literal/RE2 and case rules as readiness. At most 32 alerts are supported; matching
conditions must be unique. Rules need no IDs: changing a title, guidance, or order
does not reset deduplication or dismissal.

| Action               | Fields                                                                                                      |
| -------------------- | ----------------------------------------------------------------------------------------------------------- |
| Open a game file     | `{"type":"open_file","path":"eula.txt"}`; contained relative path, at most 512 bytes, no control characters |
| Open server settings | `{"type":"server_settings"}`; no path                                                                       |

Actions navigate to permission-checked interfaces; they never edit files or execute
commands. Detection continues without an open browser. See
[responding to console alerts](/Campfire/servers/#respond-to-console-alerts).

## Declaring save data

```json
{
  "savedata_paths": [
    { "path": "world", "required": true },
    { "path": "server.properties", "required": true },
    { "path": "plugins/config", "required": false }
  ]
}
```

| Property   | Rules                                                                                                         |
| ---------- | ------------------------------------------------------------------------------------------------------------- |
| `path`     | Literal file or directory path relative to the game-data root, independent of `work_dir`; at most 1,024 bytes |
| `required` | Boolean, defaults to `false`; missing required paths fail backup creation                                     |

Use at most 64 distinct, non-overlapping paths. Directories include their contents
recursively. Absolute paths, `..`, globs, shell expansion, symbolic links, special
files, the data root itself, and `.campfire-backup.json` are not allowed.
No component of a selected path may start with `.campfire-upload-`,
`.campfire-build-`, or `.campfire-archive-`; Spark reserves these names for
unfinished file operations. When reading an existing Ember, obsolete **optional**
declarations under those prefixes are ignored. A **required** declaration must
be corrected explicitly; it is never silently dropped from the backup policy.

Missing optional paths are recorded; restoring such a snapshot removes a path
created there afterward. At least one selected path must exist. Include saves,
player records, configuration, and custom content needed for recovery, not binaries
the installer can recreate.

This declaration enables **Save data only** backups. Without it, only full backups
are available. Changes apply to new requests immediately, independently of restart
or server-value review. See [Game backups](/Campfire/server-backups/) for restoration.

## Schema changelog

### Schema 2

- Readers normalize schema 1 definitions to the current model, marking the first
  declared port as primary when ports exist and none is designated. The source is
  not rewritten until saved. Current definitions retain an explicit no-primary
  choice; opening or saving them does not select a port.

- Adds optional `console_commands` (default `true`) to control interactive console
  input independently of console output and user permissions.
- Adds an optional primary-port designation (`primary: true`) to `required_ports`,
  used for `SERVER_PORT` and inherited player connection addresses instead of
  inferring the primary from port order.
