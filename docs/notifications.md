---
title: Notifications
description: Configure monitoring alerts, your inbox, and optional Apprise delivery.
---

- Open the **Notifications** bell in the toolbar for **your inbox**. Reading
  a message or marking all messages read affects only your account. Server
  messages follow your access to that server; Spark alerts are for administrators.
- Open a server's **Activity → Notifications** for its **delivery history**.
  [Check destinations, attempts, and failures](#activity-and-delivery-troubleshooting)
  without marking anyone's messages read.

## Push on this device

1. [Install Campfire](/Campfire/authentication/profile/#install-campfire-as-an-app).
   On iPhone and iPad, use the Home Screen app on iOS/iPadOS 16.4 or later.
2. The first time you open the app, choose **Enable notifications** and accept
   the browser's permission prompt. If permission is already granted, push
   turns on automatically unless you opted out.
3. **Not now** keeps push off until you enable it in the installed app under
   **My profile → Push notifications on this device**. The switch isn't shown
   in a browser tab. If notifications are blocked, allow them in the device's
   site or app settings first.

Turning push off on your phone leaves your desktop and inbox unchanged.

Every **new** inbox message is eligible, even while the app is closed or after
your sign-in expires. You do not need **Stay signed in on this device**.
Receiving a push neither requires nor renews a login. The lock-screen notification
does not show the message contents or mark it read. Tap it to open the inbox
and sign in if needed.

Signing out or revoking a device's session stops future sends for that session.
Signing out keeps your push preference, so the app can subscribe again at your
next sign-in. If you lose a device and its session has already expired, choose
**Sign out all other devices** in [Active sessions](/Campfire/authentication/profile/#active-sessions)
to stop push everywhere except this browser.

The panel needs a trusted HTTPS origin (`CAMPFIRE_PUBLIC_URL`) and outbound
HTTPS to the browser's push provider, not inbound public internet access.
Your device can receive notifications away from your LAN; opening a private
panel still requires its usual network or VPN access. Preserve the panel state
directory when migrating: it holds the signing identity browsers subscribed to.
Delivery is best-effort; the inbox remains the record if a device is offline.

## Plugin messages

A message marked **Plugin** comes from an [approved panel plugin](/Campfire/plugins/#inbox-notifications),
not a built-in monitoring check. Campfire prefixes the title with the plugin ID
and server name. The plugin writes the rest of the title and the message.
These messages follow server access and device push preferences, not Apprise
or Discord settings.

## Monitoring alerts

Campfire monitors servers in the background, including when no browser is open.
Resource thresholds use each server's allocation. For example, 180% CPU usage
on a two-core allocation is 90% of that allocation.

Alerts are evaluated after each resource collection cycle, every 10 seconds by
default. A threshold or recovery condition must persist for 120 seconds by default
before a notification is created. Configure collection frequency, thresholds,
and duration in [Monitoring and alerts](/Campfire/configuration/#monitoring-and-alerts).
Set an individual resource threshold to `0` to disable it.

Health alerts cover unavailable monitoring, failed runtime states, and relevant
Spark or quota failures. They do not probe game ports. Intentionally stopped
games do not produce downtime alerts.

## External delivery

Browser push, Apprise, and one-time Discord messages get **up to four
attempts**: one initial send and three automatic retries. Temporary failures
retry after 30 seconds, 1 minute, then 2 minutes. A provider can request a
longer wait. Permanent failures stop immediately.

Delivery expires **one hour after the notification was created**, even if the
panel was offline or the destination was disabled. Campfire skips retries that
would fall at or beyond that deadline. An explicit retry of an eligible failed
message resets the attempt count, not the deadline. Delivery expiry does not
delete the inbox message.

[Discord live cards](/Campfire/discord/#delivery-and-card-recovery) and
[plugin executions](/Campfire/plugins/#execution-and-recovery) have separate
recovery rules.

### Apprise monitoring and console alerts

In-app notifications work without an external service. To also send monitoring
and console alerts through Apprise, configure a complete notify endpoint:

```dotenv
CAMPFIRE_APPRISE_URL=http://apprise:8000/notify/campfire
# Optional routing tags and inline destinations:
# CAMPFIRE_APPRISE_TAGS=admins,homelab
# CAMPFIRE_APPRISE_URLS=discord://webhook_id/webhook_token
```

Apprise uses a global operator destination, not per-user routing. For console
alerts, Campfire sends the server name, alert title and guidance, not raw
console output. Treat URLs containing credentials as secrets. Restart or
recreate the panel after changing its environment settings.

Administrators can inspect delivery counts, send a test notification, and
retry unexpired failures through the [notifications API](/Campfire/api/publishing/#notifications).
For a single server message, use **Retry** in server **Activity** when available.

### Discord game-server messages

Discord destinations send selected game-server events and can publish live server
cards. They are configured separately from Apprise and personal inboxes. See
[Discord integration](/Campfire/discord/) for bot setup, destinations, filters,
cards, and delivery recovery.

Administrators can also install [panel plugins](/Campfire/plugins/) to forward
selected server events to other destinations, such as Telegram.

## Activity and delivery troubleshooting

Open a server's **Activity** tab to investigate what happened without changing
anyone's personal inbox read state:

1. Choose **Operations** to follow operations and copy or transfer jobs, **Game
   events** for mod publications, or **Notifications** for delivery outcomes.
2. Use the available filters to narrow the history. Game events offer event-type
   and field filters; notifications can be filtered by provider and destination.
3. Open a source entry to inspect its details and related notifications. Open a
   notification to inspect its destination, attempts, and source, or follow its
   Discord link when available.
4. Campfire retries temporary failures automatically. For a failed delivery,
   fix the connection or permissions and choose **Retry** if available.
   Campfire checks missing Discord receipts automatically and blocks resending
   if the original message may already exist. See
   [Discord delivery recovery](/Campfire/discord/#delivery-and-card-recovery).

Access follows the source's permissions; retry actions require the corresponding
configuration or notification-management permissions. See
[Permissions reference](/Campfire/authentication/permissions/#permissions-for-related-features).

Job retry and cancellation act on the job itself, not its notifications. Follow
[copy and transfer recovery](/Campfire/server-transfers/) for those operations.
Administrators can use **Jobs** for a cross-server job view.

## Inbox retention

Campfire keeps read and unread messages for **30 days** by default. This
applies to every inbox message, including plugin and monitoring notifications.
Cleanup waits for pending Apprise and device push deliveries. Removing a message
also removes its inbox receipts and delivery history from server Activity, not
the original event or messages already sent externally. The
[operation retention setting](/Campfire/configuration/#activity-and-game-event-retention)
controls how long Campfire keeps the original monitoring alert.

Set `CAMPFIRE_NOTIFICATION_RETENTION_DAYS` to change the age limit, or `0`
to disable age-based cleanup. This setting also applies to Apprise and
[Discord delivery history](/Campfire/discord/#delivery-history-retention),
which also has a per-destination cleanup limit. Restart the panel to apply the
change. Retention does not extend the delivery deadline.
