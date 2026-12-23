---
title: Copies and transfers
description: Copy a game server or move it to another Spark, and follow job progress and recovery.
---

## Choose an action

| Action         | Result                                                         | What you choose                                                               |
| -------------- | -------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| **Copy**       | An independent server, with settings and optionally game files | Name, Spark, resources, ports, and whether to include files                   |
| **Quick copy** | An independent server with settings and game files             | Destination Spark; Campfire generates a name and assigns available host ports |
| **Transfer**   | The existing server moved to another Spark                     | Destination Spark and host port mappings                                      |

Copies can use the same Spark or a different one. Transfers preserve the existing
server identity, ownership, access grants, schedules, and completed backups.
Copies preserve settings and backup policy, including hidden variable values, but
not access grants, schedules, notifications, historical backups, activity, or
console history.

## Before you start

Complete any pending [Ember review](/Campfire/servers/#apply-an-ember-update)
on the source, even for a settings-only copy. You can apply the update while
the game runs. Check your access before planning downtime:

- **Copy** and **Quick copy** require `servers.create`, `server.configure` on
  the source, and provisioning access on the destination Spark. Including files
  also requires `server.files.read` on the source.
- **Transfer** requires both `sparks.manage` and `servers.manage_all`.
  Owning or operating the server is not enough.

For jobs that move or copy files, finish active operations and make sure the
source Spark is online. Check that the destination is enabled, has capacity
and available ports, and supports the server's features. You can queue a job
for a disconnected destination, but work waits for both Sparks to connect.
For a transfer, that wait adds to the game's downtime.

### Space and archive limits

Check the source game directory **before planning downtime**. As with
[backups](/Campfire/server-backups/#create-a-backup), an included symbolic
link or special file (such as a socket or named pipe) causes a transfer or
copy with files to fail. Spark does not skip these entries.

Allow room for a temporary archive on each Spark and for the expanded files
on the destination. Check the limits **before stopping the game**:

- **Copy with files or Quick copy:** Leave one backup slot free on the source
  server. Its limit of **1,000 local backups** includes pending uploads.
  Campfire uses that slot for a temporary full backup of the game data, not
  the backup history. The compressed archive must fit
  the panel's `CAMPFIRE_MAX_UPLOAD_MIB` limit (**1,024 MiB** by default).
  The backup can contain up to **100,000 entries** and **100 GiB** of data
  before compression.
- **Transfer:** Count game files and completed **local backups** together.
  They share a **100,000-entry** limit and a **100 GiB** limit before
  compression. The compressed archive must also be **100 GiB** or smaller.
  The panel's upload limit does not apply. S3-only backups do not add to
  the transfer size.

A settings-only copy needs no archive and works even during startup or while
the source Spark is offline.

## Copy a server

Open a server from **Servers**, then choose **More server actions → Copy** or
**Quick copy**. You own the new server unless an Admin selects another owner
in the Copy wizard.

A settings-only copy remains **Not installed**. As for any new server, a
connected destination Spark must support a non-default restart policy; an
offline Spark is checked when it receives the configuration.

For **Quick copy** or a copy with files, the game must be **Running** or
**Stopped**. A running source stays running. Like a
[live backup](/Campfire/server-backups/#create-a-backup), a live copy captures
files as they are read and does not mirror subsequent changes. Stop the game
first if you need a consistent snapshot.

The destination is unavailable until copying finishes, then stays stopped
without running the installer. Container ports are preserved; review the
assigned host ports.

## Move a server to another Spark

1. After checking the [archive limits](#space-and-archive-limits), stop the
   server. A **Not installed** server can also be transferred.
2. Open **More server actions → Transfer** and choose a different, enabled Spark.
3. Review destination interfaces and host ports against the allowed ranges.
   Container ports and protocols stay unchanged. Ensure the destination firewall
   allows the selected ports.
4. Choose **Transfer server**. The server stays stopped throughout the transfer.
   For an installed server, the destination uses its cached runtime image or pulls
   it before placement changes. If the pull fails, the server stays assigned to
   the source. Fix registry access and retry the same job. A server that has not
   been installed does not need the image to transfer.
5. After completion, check its placement and start it when ready. The server's
   explicit **Public game address** override is preserved; an inherited address
   follows the destination Spark's default public host and mapped primary port.
   Review the connection address in the server editor before sharing it.

## Progress and recovery

Open **Activity → Operations** and select the job to follow progress, retry, or
cancel. Admins can use **Jobs** for a cross-server view. Leaving the page or
restarting the panel does not cancel a job.
Jobs retain recovery state and resume confirmed progress after panel or Spark
restarts. If a job fails, check the error. When you can fix the cause without
changing either server, retry the existing job rather than starting another.

Failed copies keep both servers reserved until the job finishes or cancellation
cleanup completes. If a copy fails because the source has no free backup slot,
cancel the job and wait for cleanup before freeing a slot and starting a new copy.
Server configuration and Ember definitions remain protected while reserved.

### Cancellation

A queued job can be cancelled without connecting either Spark. Once work starts,
cancellation removes the unfinished destination and temporary archives, preserving
the source server and its backups. Cleanup waits if a required Spark is offline.

For transfers, cancellation is available only before placement is committed.
After commitment, allow cleanup to finish instead of trying to cancel the move.
