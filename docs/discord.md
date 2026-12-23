---
title: Discord integration
description: Connect a Discord bot, publish game-server notifications and cards, and recover delivery after an outage.
---

Campfire can send game-server events to Discord and maintain a live server card.
This is separate from [personal inboxes and Apprise monitoring delivery](/Campfire/notifications/).

Each Campfire panel supports **one Discord connection: one bot and one Discord
server (guild)**. Each game server can send to several channels in that guild.
If the panel is already connected, [add server destinations](#add-server-destinations)
instead of creating another bot.

## Connect the bot

1. Create an application and bot in the
   [Discord developer portal](https://discord.com/developers/applications).
2. Sign in to Campfire as an administrator. Open **Integrations** from the
   account menu, choose **Add integration → Discord**, and enter the bot token.
3. Choose **Add bot to Discord** to install the bot. Return to Campfire,
   select the Discord server, and save the connection.
4. Use **Test delivery** on the saved connection to send a message to a
   channel before configuring game-server destinations.

The bot needs **View Channel**, **Send Messages**, **Embed Links**, **Attach Files**,
and **Read Message History** in each destination text channel. Channel overrides
can remove permissions granted by a role. Campfire checks effective permissions
and reports missing permissions for each channel. The authorization link uses
Discord's `bot` scope.

Global setup is administrator-only. Per-server configuration requires
`server.configure` and its prerequisites. Sharing console alerts also requires
console-read permission; sharing backup events requires backup-read permission.

## Add server destinations

Different game servers can share a channel and have separate cards. Each game
server can use a channel only once, even if the destination is disabled. Edit
the existing destination to change its subscriptions rather than adding another.

**Before enabling game events**, check what the game publishes. Filters select
whole events, not which fields to share. A matching message can include the
event title, body and up to 10 data fields, even fields you didn't filter on.
[Screenshots and clips](#game-screenshots-and-clips) follow as separate messages.

1. Open a game's console and choose
   **More server actions → Edit server → Integrations → Add integration**.
2. Select the saved integration and a channel, then enable the destination.
3. Choose notification categories, event filters, and optional live-card fields.
4. Save your changes, then check matching messages in Discord and delivery
   outcomes in **Activity → Notifications**.

Add separate destinations for different audiences, such as backup events in an
admin channel and a server card in a public channel. Each destination has its own
filters, card choices, and history. Changes take effect without restarting the
game. Disabling a destination preserves its channel and preferences for reuse.

Only new matching events are delivered; enabling a destination does not replay
existing activity. Power notifications report operation results and observed
state changes, not merely accepted commands. Backup notifications cover backup
and restore outcomes. Console alerts share guidance, not raw console lines or
command contents.

## Filter game events

Select event types and add optional field conditions to each type. With no rules,
all event types are included. Otherwise, an event must match at least one rule,
including all of that rule's conditions. For example, a condition on `player.joined`
does not filter a separate `game.announcement` rule.

Field comparisons are exact and case-insensitive, as in Activity history. For
example, `score=1.0` matches the string `"1.0"`, not the number `1`. **Any value**
checks that the field exists; an event missing a required field does not match. Choose **Add field
filter** to add a condition. Suggestions come from retained game-event history;
saved choices remain available after their source events expire.

## Live server cards

Enable the server card to publish a live status message, even if all notification
categories are disabled. The card includes the server name, observed runtime
status, and the server's public connection address when available. A **Public
game address** override is used exactly as entered in the server editor. Otherwise,
the card uses the Spark's default public host and the primary mapped host port,
just like public status pages. Bind interfaces are never used as fallback hosts.

Campfire never shortens the address. If it exceeds Discord's field limit after
formatting, the card directs players to ask the operator for the full address.
Public status pages still show it in full.

Select player count, capacity, and custom game fields to include. Choices come
from reported game state, with saved selections retained while offline. Registered
display labels are used when available. Flat lists, such as online player names,
are comma-separated; an empty list displays **None**. Unselected fields, server
variables, and console contents are excluded.

The preview shows unsaved choices without publishing them. Choose **Save changes**
to update the live card, then check **Card publishing** for its status. Selected
values become **Unavailable** when observations expire, Spark disconnects, the
server stops or moves, or a lifecycle operation invalidates game state.

Campfire updates the existing message as content changes and periodically checks
quiet cards. A confirmed deleted card is recreated. Permission failures, missing
channels, and network errors do not create replacement cards. Moving channels
requires removal of the old card first. Disabling a card, destination, or global
connection requests removal; restore bot access if cleanup remains pending.

A [multi-server Discord card](/Campfire/status-pages/#publish-a-live-discord-card)
requires a **public status page**. The card shows names and availability, but
anyone with the web page's URL can also see public game addresses and **all
available game readings**, including player names if reported.

## Game screenshots and clips

Game-event subscriptions forward image and video uploads as Discord attachments,
using the same event-type and field filters. Each completed upload follows its
event as a separate message, including files that arrive after the text message.
Upload retries do not create duplicate attachment messages.

Files are uploaded from retained game media; Discord does not need access to
protected panel URLs. The per-file allowance is 20 MiB. Larger files remain in
Activity and produce a notification explaining the limit. If retention removes a
file before delivery, the notification reports that it expired. Files already
uploaded to Discord remain there independently of panel retention.

## Delivery and card recovery

For a failed delivery, fix the reported problem first. If the bot lost access,
restore its permissions and verify the channel is available. **Saving unchanged
settings does not retry delivery.** Use the recovery action when available:

- **Notification:** Open the failed message in
  [Activity → Notifications](/Campfire/notifications/#activity-and-delivery-troubleshooting)
  and choose **Retry**. Retry each failed message you still want delivered.
- **Card:** Open **Card publishing** in the server's integration settings or
  the status page settings and choose **Retry card**.

| What you see                            | What to do                                                                                           |
| --------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| No Discord servers in setup             | Check that the bot was installed in the intended Discord server, then reopen its form.               |
| An unavailable channel                  | Restore bot permissions and reopen the server's integration settings to verify channel availability. |
| Unconfirmed notification                | Campfire checks for the original message automatically.                                              |
| Unconfirmed card                        | Use **Check card** to look for the message whose creation response was lost.                         |
| A deliberately deleted card             | Leave the destination enabled; Campfire periodically checks and recreates confirmed missing cards.   |
| Cleanup pending after a move or disable | Restore the bot's access to the old channel and retry.                                               |

Discord rate limits pause the affected channel or connection until its cooldown
ends. Credential failures pause the connection; channel failures pause only
that destination. Disabling either stops new sends, but an in-flight request
may still complete.

One-time notifications follow the [shared delivery policy](/Campfire/notifications/#external-delivery).
Campfire offers a retry only if both channel and connection cooldowns end before
the deadline. If a send may have succeeded, Campfire searches recent history
instead of resending. Each receipt check counts as an attempt. Live cards have
separate recovery controls.

### Delivery history retention

Completed, failed and unverified notifications share the
[inbox age limit](/Campfire/notifications/#inbox-retention). Cleanup keeps only
the newest 10,000 of these messages per destination, even when `0` disables
the age limit. Pending work and live cards do not count toward this limit.

When a message leaves history, Campfire keeps a compact deduplication receipt
for up to 90 days from message creation, capped at 100,000 per destination.
Replaying an event after its receipt expires can send it again.

Pending messages, receipt checks, and message-specific permission pauses expire
at the delivery deadline. Provider cooldowns remain in effect. Live-card
references are retained until resolved or the integration is removed.

## Rotate a token or disconnect

**For the same bot and Discord server**, edit the global connection and choose
**Change bot token**. You can keep your destinations and cards. After saving,
send a test message, check affected cards, and retry failed notifications you
still want delivered. If another administrator changed the connection while
you were editing, reload it before saving again.

**To switch bots or Discord servers**, keep the current bot's channel access
until all cards are gone. Removing a destination does not delete its Discord message.

1. Turn off all game-server cards and [status-page cards](/Campfire/status-pages/#publish-a-live-discord-card).
   Save each change.
2. Wait for the cards to disappear from Discord. For deleted pages, check
   **Integrations → Discord cards awaiting removal**. Restore bot access and
   retry any failed removals.
3. Remove all game-server destinations, including disabled ones, and save.
4. Switch the bot or Discord server, test delivery, then add the new destinations.

Before deleting a game server or disconnecting the bot, also turn off the
affected cards, save, and wait for removal while the bot still has access.

Disabling the integration pauses delivery without discarding settings, even
when Discord is unavailable. **Remove integration** disconnects its game servers
and removes the saved credentials, destinations, and delivery records. Existing
Discord messages remain as history.

## Back up and restore

Preserve the panel database and the `integration-secrets` directory under the
panel's state directory as a matching backup. The directory contains the
encryption key and encrypted token files; a database backup alone is insufficient.

1. Stop the panel and take a consistent database and state backup, following
   [Backup and disaster recovery](/Campfire/operations/backups/). Include both the database and
   filesystem state when using PostgreSQL.
2. Restore the matching database, key, and credentials together. Preserve private
   ownership and permissions so only the panel's operating-system user can read
   the key and token files.
3. Start the panel, test the connection, and check publishing and delivery status.
   Pending work and saved card references survive restarts, but restarting
   does not extend the notification delivery deadline.

If the key is missing or damaged, restore it from the matching backup. Campfire
does not replace a missing key while encrypted credentials exist. Avoid clearing
message identities: an interrupted send may have succeeded before its response
was lost.

## Supported scope

- Custom scalar and flat-list state requires a reporting mod. See
  [Game integrations](/Campfire/game-integrations/); there is no separate structured
  player-roster protocol.
- Discord commands and inbound chat are not supported.
