---
title: Plugin examples
description: Build and try Campfire plugins that remember backups, add a game night page, publish a digest or send Telegram messages.
---

Start with [Last backup](#last-backup) to try an event handler without credentials or network access. [Game club](#game-club) adds pages to the panel. [Backup digest](#backup-digest) and [Telegram](#telegram) send data to external services when enabled and triggered.

## Build and test

Run the build command for your chosen example from the repository root. You need a POSIX shell, Docker and Info-ZIP `zip`. To use a local compiler instead of Docker, see [Build and preview the package](/Campfire/plugin-development/#build-and-preview-the-package).

To test all four examples without sending real messages, install Make, Node.js 24 or later, `unzip` and the Go version specified in `backend/go.mod`, then run:

```sh
make test-plugin-sdk
```

This builds fresh packages, checks Telegram's requests in Node.js and runs all four packages in Campfire's sandbox. The tests capture requests locally and need no credentials.

To try an example on a panel, [install and approve](/Campfire/plugins/#install-and-approve) the `.campfire-plugin` package. Review the permissions and configure any settings described below before enabling it.

## Last backup

The [backup example](https://github.com/dougmaitelli/Campfire/tree/master/plugins/examples/backup) remembers the ID of the last successful backup event. Its manifest requests `events.backups` and `storage` and subscribes only to `backup.succeeded`, so a failed backup never overwrites the last success.

```sh
plugins/build.sh plugins/examples/backup .cache/plugins/backup.campfire-plugin
```

Assign a server and check **Plugins → Activity** after its next successful backup. The handler saves the event ID in private storage without sending a notification:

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

All assigned servers share the `last_backup` key. For a separate record per server, see [Backup digest](#backup-digest).

To [write your own plugin](/Campfire/plugin-development/#write-a-plugin), copy `plugins/examples/backup/` to a new directory under `plugins/`, give it a unique `id` in `manifest.json` and edit `main.go`.

## Game club

The [Game club example](https://github.com/dougmaitelli/Campfire/tree/master/plugins/examples/club) adds a **Game night** meetup calendar to the sidebar and a **Find a party** tab to assigned servers.

```sh
plugins/build.sh plugins/examples/club .cache/plugins/club.campfire-plugin
```

The [manifest](https://github.com/dougmaitelli/Campfire/blob/master/plugins/examples/club/manifest.json) declares `ui.pages` for both pages and `servers.read` so the tab can display the server name. Open the tab and choose **Invite players** to request the manual `invite` action. Campfire checks your [permission to run actions](/Campfire/plugins/#delegate-manual-actions) and asks for confirmation.

**Confirming the invitation sends an inbox notification to everyone who can view the server.** The handler uses `notifications.send`; opening the tab alone sends nothing.

## Backup digest

The [digest handler](https://github.com/dougmaitelli/Campfire/blob/master/plugins/examples/digest/main.go) reads `trigger.kind` to distinguish backup events from `report` actions. On `backup.succeeded` it stores the event ID under the server ID. The action publishes the latest ID or `none observed` without starting a backup.

```sh
plugins/build.sh plugins/examples/digest .cache/plugins/digest.campfire-plugin
```

**Running the action sends server and backup event identifiers to ntfy.sh.** Before enabling the plugin, reserve a private topic, restrict read and write access and configure `topic` and the secret `token`. Use a single topic of up to 64 ASCII letters, digits, underscores or hyphens and a token of up to 256 bytes. Server IDs must fit the 128-byte storage key limit.

The [manifest](https://github.com/dougmaitelli/Campfire/blob/master/plugins/examples/digest/manifest.json) supports both manual and scheduled runs. Run **Send backup digest** on an assigned server or [schedule it](/Campfire/schedules/#plugin-actions) for each morning. Enabling the plugin does not create a schedule.

## Telegram

The [Telegram example](https://github.com/dougmaitelli/Campfire/tree/master/plugins/examples/telegram) forwards power, backup and restore events to a chat.

```sh
plugins/build.sh plugins/examples/telegram .cache/plugins/telegram.campfire-plugin
```

1. Create a bot with Telegram's **BotFather**. Start a conversation with the bot or grant it permission to post in the destination.
2. Enter the `bot_token` secret without the `bot` prefix. Set `chat_id` to a numeric ID or `@channelusername`. Each value must fit 256 bytes.
3. Select the servers and approve power and backup events and access to `api.telegram.org`.

**Once enabled, the plugin sends real messages.** Each attempt calls `sendMessage` once with up to 4,096 UTF-8 bytes of plain text. The token goes in the URL path, never the message. Rotate it with BotFather if exposed.

After the next server state change or backup, compare the plugin's activity with the Telegram chat. A server operation and its subsequent state change can produce separate messages.
