---
title: Notifications
description: Configure monitoring alerts, your inbox, and optional Apprise delivery.
---

**Notifications** holds messages for your account. Reading a message or marking
all messages read affects only your inbox. Server messages follow your access to
that server; Spark alerts are reserved for administrators.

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

### Push on this device

[Install Campfire](/Campfire/authentication/#install-campfire-as-an-app).
The first time you open the app, choose **Enable notifications** and accept
the browser's permission prompt, or choose **Not now**. You can change
this later in **My profile → Push notifications on this device**. If permission
is already granted, push turns on automatically unless you opted out. If
notifications are blocked, allow them in the device's site or app settings first.
On iPhone and iPad, use the Home Screen app on iOS/iPadOS 16.4 or later.

Every **new** message in your inbox is eligible, including while the app is
closed or after your sign-in expires. You do not need to select **Stay signed
in on this device**: receiving a push neither requires nor renews a login. The
lock-screen notification does not expose the message contents or mark it read.
Tapping it opens the inbox and asks you to sign in if needed. Turning push off on your
phone leaves your desktop and your inbox unchanged. Signing out or revoking the
device's session stops future sends for that session. Signing out does not turn
off your push preference: the app can subscribe again at your next sign-in.
If you lose a device and its session has already expired, choose **Sign out all
other devices** in [Active sessions](/Campfire/authentication/#active-sessions) to stop push everywhere
except this browser.

The panel needs a trusted HTTPS origin (`CAMPFIRE_PUBLIC_URL`) and outbound
HTTPS to the browser's push provider, not inbound public internet access.
Your device can receive notifications away from your LAN; opening a private
panel still requires its usual network or VPN access. Preserve the panel state
directory when migrating: it holds the signing identity browsers subscribed to.
Delivery is best-effort; the inbox remains the record if a device is offline.

### Apprise monitoring messages

In-app notifications work without an external service. To also send monitoring
messages through Apprise, configure the panel with a complete notify endpoint:

```dotenv
CAMPFIRE_APPRISE_URL=http://apprise:8000/notify/campfire
# Optional routing tags and inline destinations:
# CAMPFIRE_APPRISE_TAGS=admins,homelab
# CAMPFIRE_APPRISE_URLS=discord://webhook_id/webhook_token
```

This is a global operator destination for monitoring messages, not per-user
routing. Treat URLs containing credentials as secrets. Restart or recreate the
panel after changing its environment settings.

Administrators can test delivery and inspect or retry failed deliveries from
Notifications. If Apprise asks Campfire to wait 24 hours or longer before
retrying, Campfire marks the delivery failed rather than retrying early.
External delivery failures leave the in-app message intact.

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
[Accounts and access](/Campfire/authentication/#permissions-for-related-features).

Job retry and cancellation act on the job itself, not its notifications. Follow
[copy and transfer recovery](/Campfire/server-transfers/) for those operations.
Administrators can use **Jobs** for a cross-server job view.
