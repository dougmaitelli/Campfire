---
title: Servers
description: Operate servers, use the console, edit configuration, and apply Ember updates.
---

## Open and operate a server

From **Overview** or **Servers**, you can start, stop, or restart a server.
Open the server to follow its console output. If you lack console access,
Campfire opens the first section you can use.

If you have permission, choose **More server actions → Run plugin action**
to [run an assigned plugin](/Campfire/plugins/#delegate-manual-actions).
Plugins can also add [server tabs](/Campfire/plugins/#plugin-pages).
Opening a tab does not grant permission to run actions.

Check **Updates and pending changes** for Spark, Ember, game, and runtime image
updates, deployments that need syncing, and changes that require a restart.
Administrators can manage agent updates through **View Spark**. For an
[Ember update](#apply-an-ember-update), follow the notice on the server.

Start, restart, game updates, reinstalls, and runtime image updates use the
configuration already stored on Spark. A pending Ember review does not apply
the new definition or prevent these actions. First installation, configuration
sync, and transfer to another Spark still require reviewed settings.

Sync saved changes before relying on them. Unsynced resource or port changes
can block operations that would reuse an old allocation. If **Deployment sync
pending** appears after reverting an edit or upgrading Campfire, sync to confirm
the allocation on Spark.

Use **Install** for a new server. If a reinstall fails or is interrupted, use
**Retry reinstall** to run the deployed installer again, even during Ember review.
The retry defaults to keeping existing files.

Dismissing a failure does not resolve it or change the server's state.

Power controls require `server.operate`. Updating or reinstalling game files
requires `server.reinstall`, not `server.configure`. A running process does not
necessarily mean the game is ready for players; check its output during startup.
While the game is **Starting**, wait for **Running** before restarting or updating
game files. If startup stalls, use **Stop** (or **Kill** if needed), correct the
problem, then start the server again.

Install and reinstall always pull the configured runtime image and, if present,
its installer image, even when cached. Tags resolve to their current registry
version; a pinned digest stays pinned. Start and restart use the server’s selected
local image without contacting the registry. Pulling the same tag for a different
server does not change that selection. SteamCMD game updates refresh only the
managed SteamCMD installer, not the runtime image.

## Update the runtime image

Spark checks registry metadata hourly for installed running and stopped servers.
Servers using the same tag on a Spark share the check, including equivalent
Docker Hub names. **Runtime image update available** means Spark confirmed
that the registry image differs from the selected image for this host’s platform.
The check does not pull images or restart servers. Digest-pinned images are skipped.
If Docker cannot verify the platform image, no notice is shown and Spark retries
after five minutes. You can still request an update manually.

Choose **More server actions → Update runtime image** when the installed server
is **Stopped** or **Running**. If it stays in **Starting**, stop it before updating.
This requires `server.reinstall` and a Spark that supports runtime updates. Spark
pulls the image configured on that Spark without running the game installer.
Watch the pull in the console. If the pull fails or the image is unchanged,
the game is not stopped.

When the image changes, a stopped server uses it on the next start. A running
server stops gracefully and starts with the new image, the same data directory
and the deployed configuration, including changes waiting for a restart. If the
replacement fails to start, Spark tries to start the previous image and reports
the outcome. This does not roll back changes to files or settings. Check the
console for game readiness after startup.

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
version. To switch to another tag or digest, change the image and sync the
deployment first.

## Update game files

For running native SteamCMD servers, Spark compares the installed build with
Steam’s public branch. **Game update available** means the builds differ.
An unknown build does not trigger a notice. Each Spark shares one hourly lookup
per App ID, refreshes it after a successful install or update, and retries failed
lookups after five minutes. Checks do not download files or stop the game.

Back up important saves before choosing **Update game files**. Steam can replace
modified files even though the update does not clear the directory. Spark pulls
the managed installer image (`steamcmd:latest`) before stopping a running game.
If the pull fails, the game stays running. Follow the installer in **Console**,
then start the game yourself. Campfire does not run SteamCMD on normal starts
or restarts.

If a download fails or is interrupted, retry **Update game files** with
`server.reinstall` permission. Neither **Install** nor **Start** can resume it.
After a Spark crash, game files stay locked until Spark removes any surviving
installer container, including one started by a restore.

A full portable backup can roll back the game without running SteamCMD.
A save-data backup cannot repair an incomplete update: finish the update
before restoring saves. On a never-installed server, a save-data restore
installs the game first. Do not use a clean reinstall for a routine update.

## Console

Use **Console** to follow Docker image pulls, installer output, and the running
game's standard output and error streams. Reading output requires
`server.console.read`; sending commands requires `server.console.write`. A Log
viewer can follow output without power controls or command access. See the
[permission hierarchy](/Campfire/authentication/permissions/#permission-hierarchy).

**Console** shows current CPU, memory, and game-data disk usage. CPU and memory
history covers the last hour. CPU percentages use the allocation in effect
when each reading was taken. Changing the core count does not rescale earlier
readings. Gaps indicate unavailable readings. Disk usage has no history.
For [secondary game readings](/Campfire/game-integrations/publishing/#secondary-state-fields),
choose **Show details**.

**Uptime history** covers the last 24 hours in 15-minute intervals, even for
servers without a public status page. Percentages include time when availability
was unknown, such as when Spark disconnected. History can lag live status by up
to five minutes. It measures [observed availability](/Campfire/status-pages/#availability-history),
not whether players can connect.

### Send a command

If the game supports interactive commands and you have console write access,
enter a game command and choose **Send command**. Commands go to the game's
console input, not a shell on the Spark host. Games without command support
show console output without command entry or history.

### Reuse commands

With console write access, choose **Save command as snippet** to share a typed
command with other operators. Each server can have up to 100 shared snippets.
Reopen the command list to refresh it, or type part of a name or command to
filter it. To delete a snippet, use its delete action or highlight it and press
**Shift+Delete**, then confirm.

**Command history** records up to 100 recent submissions per server, including
the exact text, operator, and time. Anyone with console read access can search
it. This is not a complete audit trail: a command can succeed even if Campfire
cannot save it to history. A history failure never resends the command.

With write access, select a snippet or history entry to edit it **without
sending it**. Use ↑/↓ and **Tab** or **Enter** to select a snippet. With the
list closed, ↑/↓ recalls commands from the current session. Review the command,
then press **Enter** to send it.

### Logs and reconnection

The console loads recent output and follows new lines while connected. Reopening
or reconnecting refreshes recent output; it is not a permanent log archive. Use
the game's own log files for older records.

If output stops, check Spark connectivity and server status. Reverse proxies must
allow streaming responses without buffering. For stored files and snapshots,
see [Game files](/Campfire/server-files/) and [Game backups](/Campfire/server-backups/).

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

Choose **More server actions → Edit server** to change game settings in
**Variables**, adjust resources, or edit port mappings. To override the startup
command, edit **Startup command text** under **General**. Ember variable
placeholders are supported. **Use Ember default** removes the override.
Startup command changes apply on the first start or restart after sync.

### Port mappings

You can publish any or none of the Ember's declared ports. When you create a
server, Campfire suggests available host allocations with the same port number
and protocol. Choose a host allocation for each port you want to publish and
remove the rest. Editing a server preserves its saved mappings.

Use **Add mapping** for another declared or custom port. A value such as
`2456/udp` requires a UDP host allocation; a bare number takes the protocol
from the host allocation. Each container port can appear once per protocol,
and each mapping needs its own available host binding.

`SERVER_PORT` uses the primary container port if its number and protocol are
mapped, otherwise the first mapped container port. With no mappings, it uses
the primary, then the first declared port, or stays empty if neither exists.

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

Check the resulting address before sharing it. Public status pages and shared
cards use the address from the saved configuration, which may differ from
what the running game uses.

For games on different public IPs, or networks with external port translation,
set each server's complete override. Two games can use the same port on different
interfaces without sharing a public address.

This is display information, not a network setting. Configure port mappings,
firewalls, forwarding, and DNS separately. You can change or clear it with normal
server-edit access, without restarting the server.

## Automatic restart

**Automatic restart** controls what Docker does after the game process exits:

- **Unless stopped** (default): restart after clean or failed exits, and after Docker restarts unless the server was stopped.
- **On failure**: restart only after a nonzero exit. A clean exit or Docker daemon restart alone does not start the game.
- **Never**: leave the server exited until started manually or by a schedule.

The policy applies to the game container, not the installer. Saving does not
restart a running server. **Stop** and **Kill** disable container restarts before
stopping it. The next start uses the policy deployed to Spark.

A backup configured to stop the game syncs the saved configuration first. If
sync fails, the backup does not stop the game. Other backups do not need this sync.

Non-default policies require a Spark with restart-policy support. If a connected Spark lacks this feature, you can keep an existing setting or return to **Unless stopped**, but cannot select a new non-default policy. If the Spark is disconnected, you can save the choice; support is checked when the configuration is delivered.

## Restart requirements

Configuration edits can be saved while the server runs. **Deployment sync pending**
means Spark still needs to acknowledge the saved settings. **Restart required**
means the settings deployed to Spark differ from those currently running.
If both appear, sync before restarting to apply all saved changes. Names,
descriptions, public game addresses, save-data paths, and log-monitoring rules do
not require a restart.

You can edit CPU, memory, disk, and host ports while the server runs. Resources
still in use stay reserved until Spark confirms they’re free.
The dashboard, server list, and console show the limits Spark reports with each
reading. After a restart, the meters switch to the new limits with the first
new reading. A gap during restart means Campfire could not match the reading
to a container. Saving a higher limit can reserve capacity before it takes effect.
Compare the running and saved limits in server details. **Current: Unknown**
means Spark has not reported the running limit.

## Apply an Ember update

After an administrator [updates the shared definition](/Campfire/embers/#definition-updates),
open **Updates and pending changes** on the server. Follow the notices in order,
skipping any that do not appear:

1. **Ember update available:** saved values need review, even if the Ember
   only adds an optional variable. An administrator with `servers.manage_all`
   must choose **Review Ember update**, check the changed settings, and select
   **Update Ember**. `server.configure` alone is not enough.
2. **Deployment sync pending:** choose **Sync deployment** (`server.operate`)
   to send the saved settings to Spark. If the definition changed without
   requiring new saved values, you can sync without opening the review wizard.

Review and sync do not stop the game or run the installer. After syncing,
choose the next step based on what changed:

- **Runtime image changed:** choose [Update runtime image](#update-the-runtime-image)
  before restarting. Spark pulls before stopping the game and restarts it only
  if it was running and the image changed. Restart manually only if **Restart
  required** remains after a successful update.
- **Configuration only:** if **Restart required** appears, choose **Restart
  server** (`server.operate`) when players can disconnect. A stopped server
  uses the deployed configuration on its next start. Save-data paths apply
  without a restart.
- **New files needed from the installer:** stop the server, choose **Reinstall
  server** (`server.reinstall`), then start it when installation finishes.
