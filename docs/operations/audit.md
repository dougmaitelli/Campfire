---
title: Audit and retention
description: Find out which actions Campfire records and choose how long to keep activity, notifications, and delivery history.
---

Open **Audit** to review administrative actions. For your own recent actions,
use [My action history](/Campfire/authentication/profile/#my-action-history).
To query records from a script, see [the audit API](/Campfire/api/guide/#read-audit-history-by-page).

Filter by the exact action name, such as `server.restart` or `ssh_key.add`.
To find updates to a specific status page, use `status_page.update` as the
action and `status-page:my-page` as the target, replacing `my-page` with the
page ID.

## Audit coverage

The Audit page records administrative actions, permission changes, console-command
submission (not command text), and browser backup/file downloads. SFTP records
file mutations, denied file actions, and one transfer record per opened download.
Downloads remain pending until they finish; partial, disconnected, or uncertain
transfers are marked interrupted. A successful transfer means the server finished
sending the data, not that the client saved it to disk.

Successful upload chunks, archive-progress polls, file metadata probes,
notification read acknowledgements, and local configuration previews are omitted.
Failures and permission denials on those routes are still recorded. Standalone
API file reads (including raw chunk reads outside a tracked download) remain
audited so selecting a different read endpoint cannot bypass the audit trail. Remote Ember
URL previews remain audited because they initiate an outbound request. Repeated
SFTP authentication failures are aggregated into rate-limited security logs, without
supplied credentials or usernames.

Audited mutations and download starts fail closed if their audit intent cannot be
stored. Routine successful polling and inbox acknowledgements do not depend on
audit storage. Accepted requests and later operation/job results remain separate
records where the operation has a tracked lifecycle.

## History retention when upgrading

Choose your limits **before starting the upgraded panel**. Cleanup applies to
existing records at startup. Set `CAMPFIRE_NOTIFICATION_RETENTION_DAYS=0` to
keep inbox messages indefinitely.

Audit and completed operation history are retained for **90 days** by default.
Inbox notifications, including unread messages, expire after **30 days**
by default. The same age limit applies to Apprise and Discord delivery history.
[Discord history cleanup](/Campfire/discord/#delivery-history-retention) also
limits completed and failed messages per destination.
To keep audit and completed operation history indefinitely, set
`CAMPFIRE_AUDIT_RETENTION_DAYS=0` and `CAMPFIRE_OPERATION_RETENTION_DAYS=0`.
See the
[settings reference](/Campfire/configuration/#activity-and-game-event-retention).

Pending push, Apprise and one-time Discord messages are subject to the
[delivery limits](/Campfire/notifications/#external-delivery). Upgrading resets
neither the attempt count nor the deadline measured from message creation.
If Discord receipt checks were paused or exhausted, Campfire may mark the
delivery unverified without resending the message to avoid duplicates.
