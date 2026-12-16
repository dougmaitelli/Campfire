---
title: Servers
description: Operate servers, use the console, edit configuration, and apply Ember updates.
---

## Open and operate a server

Server rows in **Overview** and **Servers** open the console directly. Both lists
provide Start, Stop, and Restart controls. If you cannot read the console, the
server page shows the first tab you can access instead.

**Updates and pending changes** groups Spark, Ember, deployment, game, runtime
image and restart notices above the resource tiles. A single notice starts
expanded. For multiple notices, select the heading to expand the list.
**View Spark** opens the node’s details, where administrators can manage its
update. If an Ember update requires review, apply it before updating game files.
In **Overview** and **Servers**, expand the pending changes count to see
multiple server notices.

Server-wide actions show progress above the resource tiles, even when you switch
tabs. Backup creation stays in **Backups**. A restore affects the whole server,
so its progress appears above the tiles unless you're following it in the restore
dialog. File operations stay in **Files**. Success messages disappear after
five seconds. You can dismiss a failure without changing the server's state.
Recovery instructions stay visible until recovery is resolved.

Power controls require `server.operate`. Updating or reinstalling game files
requires `server.reinstall`, not `server.configure`. A running process does not
necessarily mean the game is ready for players; check its output during startup.

Install and reinstall always pull the configured runtime image and, if present,
its installer image, even when cached. Tags resolve to their current registry
version; a pinned digest stays pinned. Start and restart use the server’s selected
local image without contacting the registry. Pulling the same tag for a different
server does not change that selection. SteamCMD game updates refresh only the
managed SteamCMD installer, not the runtime image.

## Update the runtime image

Spark checks registry metadata hourly for installed running and stopped servers.
Servers using the same tag on a Spark share the check, including equivalent
Docker Hub names. Only a confirmed difference for the Spark’s platform shows
**Runtime image update available** on the dashboard, server list and server page.
The check does not pull images or restart servers. Digest-pinned images are skipped.
If Docker cannot verify the platform image, no notice is shown and Spark retries
after five minutes. You can still request an update manually.

Choose **More server actions → Update runtime image** on an installed server.
This requires `server.reinstall` and a Spark that supports runtime updates. Spark
pulls the configured image without running the game installer. If the saved
configuration changes after you open the confirmation, review the new settings
and confirm again. Watch the pull in the console. If the pull fails or the image
is unchanged, the game is not stopped.

When the image changes, a stopped server uses it on the next start. A running
server stops gracefully and starts with the new image, the same data directory
and the saved configuration, including pending changes. If the replacement fails
to start, Spark tries to start the previous image and reports the outcome. This
does not roll back changes to files or settings. Check the console for game
readiness after startup.

If Spark cannot recover a server’s image selection after an upgrade, check Docker
availability and Spark storage. Spark retries on server access and blocks pulls
of that tag and image cleanup until the selection is safe. Other servers can
still run.

After starting a replacement or recovering an interrupted update, Spark retries
Docker inspection before deciding whether to roll back. If it cannot confirm
the active image, **Runtime image recovery pending** appears. Check Docker and
Spark storage, then restart Spark to retry recovery. Alternatively, choose
**Stop** or **Kill** to cancel recovery and stop the server. The previous image
remains selected. If Spark cannot confirm the stop, recovery stays pending and
Spark retries the requested stop when it restarts. Starts, restarts, updates
and transfers are blocked until recovery is resolved.

Spark does not stop a running server if it cannot determine whether the pulled
image changed for this host. If Spark restarts before recording a completed
stop, it leaves an inactive game stopped rather than assuming it should start.

If the local image was removed, use **Update runtime image** to fetch the current
version. To switch to another tag or digest, change the configured image first.

## Console

Operators with console write permission can save a typed command by choosing
**Save command as snippet** at the bottom of the command dropdown. Each server can have up to 100 shared snippets. Reopening the dropdown refreshes the list.
Type a name or part of a command to filter, or use the chevron to browse all
snippets. Click to insert, or highlight with ↑/↓ and accept with Tab or Enter.
Selecting never sends: edit the text, then press Enter or **Send**. With the
list closed, ↑/↓ recalls commands from your current console session.
To remove a snippet, hover over its suggestion and click the trash icon, or
highlight it with the arrow keys and press Shift+Delete. Confirm to delete it.
On touchscreens the icon is visible without hovering.

The clock opens **Command history**, separate from snippets. It shows up to 100 recently recorded console submissions for that server, with the operator and time.
This is a convenience history, not a complete audit trail: a command may succeed even if its history entry cannot be saved. A history failure never resends a command.
Anyone with console read permission can search it. Text is stored as entered;
operators with write permission can click a row (or focus it and press Enter)
to copy the command into the terminal input without executing it.

For running native SteamCMD servers, Spark automatically compares the installed build with Steam’s public branch. Each Spark shares an hourly Steam lookup across running servers with the same App ID. It refreshes that lookup after a successful install or update and retries failed lookups after five minutes. A known mismatch shows **Game update available** in the Servers list and server page. No warning is shown for an unknown build. Checks do not download game files or stop the server.

For a native SteamCMD Ember, choose **Update game files** to check Steam and apply updates. Spark pulls the current managed installer image (`steamcmd:latest`) before stopping a running game. If the image cannot be fetched, the game stays running. Watch the installer in the console, then start the game yourself. An update does not clear the directory, but Steam can replace modified game files; back up important saves first. If a game download fails or is interrupted, retry the update in place with `server.reinstall` permission; a first-time Install or Start cannot resume it. A full portable backup can roll the game back without running SteamCMD. A save-data-only backup cannot repair an incomplete update: finish the update first, then restore the saves. On a new, never-installed server, a save-data restore still installs the game first. After a Spark crash, game files stay locked until Spark has removed any surviving installer container, including one started by a restore. Do not use clean reinstall for a routine update. Normal starts and restarts of the vanilla example do not invoke SteamCMD.

The console shows installer output during installation and the game's standard
output and error streams while running. When Spark explicitly pulls an image
for an install, update, reinstall, or restore, the console shows Docker's own pull output.
Reading output requires
`server.console.read`; sending commands requires `server.console.write`. A Log
viewer can follow output without power controls or command access. See the
[permission hierarchy](/Campfire/authentication/#permission-hierarchy).

CPU and memory graphs show measurements from the last hour; gaps indicate
unavailable readings. Resource bars show current usage, including game-data disk
usage. Disk usage has no history graph.

**Uptime history** shows the last 24 hours of completed availability observations
for this server, even if it is not on a public status page. Read the 15-minute
bars from left to right. Green is online and ready, red is observed offline or
not ready, and yellow is unknown (for example, a disconnected Spark). The
percentages include unknown time. The end time can lag live status by up to
five minutes; this is not an external connectivity test.

The dashboard and server list show primary game readings only. If the game integration
publishes [secondary readings](/Campfire/game-integrations/#secondary-state-fields), select
**Show details** on the console to see them together. Details stays open during live
updates and starts collapsed the next time you open the console.

### Send a command

Enter a game command and choose **Send command**. Commands go to the game's
console input, not a shell on the Spark host. Use the syntax supported by the game.

### Logs and reconnection

The console loads recent output and follows new lines while connected. Reopening
or reconnecting refreshes recent output; it is not a permanent log archive. Use
the game's own log files for older records.

If output stops, check Spark connectivity and server status. Reverse proxies must
allow streaming responses without buffering. Use the **Files** and **Backups**
tabs for [game files](/Campfire/server-files/) and [snapshots](/Campfire/server-backups/).

## Respond to console alerts

Embers can define actionable error rules. Detected issues appear under **Needs
attention**, including after a process exits, and generate a notification. Follow
the guidance to open the relevant file or settings; these shortcuts do not change
configuration or run commands for you.

Console excerpts require console-read access, and file/settings shortcuts require
the corresponding permissions. Dismissing an issue requires `server.operate` and
dismisses that occurrence for all server users. A new execution can trigger the
same rule again; issues from earlier executions are archived.

See [Ember alert rules](/Campfire/ember-schema/#actionable-console-errors) to customize
detection.

## Inspect crash records

Open **Activity → Alerts** and select a crash to inspect its container ID, exit
time, exit code, and reason. The reason is **Out of memory** only when supported
by a recent OOM event followed by a fatal exit; otherwise it is **Unknown**.
An OOM incident affecting a child process does not by itself mean the server
crashed. Successful exits and intentional stops are excluded even after an OOM
incident. Exit code **137 alone does not confirm an out-of-memory kill**. Activity ordering and retention use the
exit time; separate start and recording timestamps are not retained.

Crash records cover abnormal game-container exits, including exits followed by
Docker's automatic restart. Successful exits, installer containers, and observed
intentional stops are excluded. Managed stop intent has a short expiry so a failed
stop cannot suppress later crashes indefinitely. These are diagnostic records,
not a recovery mechanism: recording a crash does not change the server's [automatic restart policy](#automatic-restart).

Viewing a server allows reading crash metadata. The captured console tail requires
`server.console.read`; console text is neither included in Activity summaries nor
searched. Evidence is limited to the last 200 lines and 16 KiB and may contain
sensitive game output. Logs may already be unavailable when a crash is observed.

The panel retains at most **100 records per server for 30 days**. Spark keeps at
most **8 records per server** for reconnect replay, outside game data and backups.
Expired evidence is removed by background cleanup, and deleted-server runtime
evidence is removed during deletion. Docker's own event history is bounded, so
outages or rapid repeated crashes can leave gaps; this is not a complete crash
archive. Crash records currently appear in Activity, without additional inbox or
external notifications.

## Edit a server

Open **More server actions** on the server page and choose **Edit server**.
This opens the existing editor directly and appears only when you can edit the
server. Management actions share this menu, with **Delete** last when permitted.
Resource links from other pages open a read-only details drawer without leaving
the current page.

Configure game settings in **Variables** and adjust resources and port mappings
as needed. Publish none, some, or all of the Ember’s declared container ports. On creation, the wizard lists each declared port and preselects only an available host allocation with the same number and protocol. Choose a host allocation for each row you keep. Remove a row to leave that port unpublished; remove all rows to publish nothing. A container port may appear once per protocol, and each mapping needs its own available host binding. **Add mapping** starts blank; choose an Ember suggestion or type a custom port in the same **Container port** field. A value such as `2456/udp` restricts the host choices to UDP; a bare number takes the protocol from the host allocation. Editing a server preserves its saved mappings. `SERVER_PORT` uses the primary if its number and protocol are mapped; otherwise it uses the first mapped container port. With no mappings it uses the primary, then the first declared port, or stays empty. To customize the imported startup command for this server, edit
**Startup command text** under **General**, or select **Use Ember default** to
reset it. Ember variable placeholders are supported; changes to the startup
command apply on the next server restart.

### Public game address

Set **Public game address** in the server editor to override the connection text
players should use: an IP, hostname, URL, or custom connection string, with or
without a port. An override is used exactly as entered; include any needed port.
For a domain with an SRV record, you can enter the domain alone.

Leave the override empty to inherit the Spark's **Default public host**, combined
with the Ember's explicitly designated primary game's mapped host port. Its
container port supplies `SERVER_PORT`; its matching container port and protocol
select the published host port. Neither mapping order nor required-port order
chooses the primary. Without a designation or matching mapping, no address is
derived. Multiple matching mappings must agree on the host port. Campfire never
guesses a public host from a bind interface. If no address can be derived, enter
a complete override.

Connection previews reflect the saved configuration, not proof that the running
game has adopted it.

The editor shows the resulting connection address and whether it is inherited.
Public status pages and shared cards use that same result. It is also visible in
the server details drawer, but not in internal server lists.

For games on different public IPs, or networks with external port translation,
set each server's complete override. Two games can use the same port on different
interfaces without sharing a public address.

This is display information, not a network setting. Configure port mappings,
firewalls, forwarding, and DNS separately. You can change or clear it with normal
server-edit access, without restarting the server.

## Automatic restart

In the server wizard, **Automatic restart** controls what Docker does after the game process exits:

- **Unless stopped** (default): restart after clean or failed exits, and after Docker restarts unless the server was stopped.
- **On failure**: restart only after a nonzero exit. A clean exit or Docker daemon restart alone does not start the game.
- **Never**: leave the server exited until started manually or by a schedule.

The setting applies to the game container on the next Campfire start, not to the installer. Saving does not restart a running server. Campfire's **Stop** and **Kill** disable container restarts before stopping it; the next start uses the saved policy again. A backup configured to stop the game synchronizes the saved configuration before stopping it, so the replacement container uses the saved policy. If synchronization fails, the backup does not stop the game. Backups without that option do not need this sync.

Non-default policies require a Spark with restart-policy support. If a connected Spark lacks this feature, you can keep an existing setting or return to **Unless stopped**, but cannot select a new non-default policy. If the Spark is disconnected, you can save the choice; support is checked when the configuration is delivered.

## Restart requirements

Configuration edits can be saved while the server runs. Spark receives the saved
settings without recreating the running container. **Restart required** appears
when the saved container settings differ from those currently running. Names,
descriptions, public game addresses, save-data paths, and log-monitoring rules do
not require a restart.

You can edit CPU, memory, disk, and host ports while the server runs. Resources
still in use stay reserved until Spark confirms they’re free.
In server details, **Current: Unknown** means Spark has not reported the running
limit. The saved limit is shown separately. While the drawer is open, it keeps
checking until the running values match the saved settings.

## Apply an Ember update

When an imported Ember changes, **Ember update available** appears on the server
page and in the server lists, including for running servers. Choose **Review
Ember update** to apply the updated definition to the saved configuration. This
does not stop the server or run the installer. Save-data paths apply immediately;
container changes take effect on the next restart. The available-update and
pending-restart notices are independent, so both can appear if the Ember changes
again before a restart.

See [Ember definition updates](/Campfire/embers/#definition-updates)
for changes to the reusable game definition, and
[copies and transfers](/Campfire/server-transfers/) to duplicate a server or move
it to another Spark.
