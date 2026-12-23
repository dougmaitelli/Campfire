---
title: Game backups
---

Use a server's **Backups** tab for that server's snapshots. The main **Backups**
page is a library that also includes archives with **No server**.

**Before unpinning or deleting, download and verify any backup you need to keep.**
Unpinning a server backup makes its local and S3 copies eligible for retention
cleanup again. Check where the backup is stored, then unpin it if needed.

- On the server, **Delete local** removes only the Spark copy. **Delete S3**
  removes only the off-host copy and stops automatic S3 uploads for that archive.
- In the main **Backups** library, **Delete** permanently removes **all remaining
  copies** of the archive, even if it still belongs to a server.

Deleting a server instead [preserves its backups](#server-deletion-and-independent-archives).
Deleting backups requires `server.backups.delete`. See the
[Permissions reference](/Campfire/authentication/permissions/#permission-hierarchy)
for separate grants and the Backup maintainer preset.

| Goal                       | Where to start                                      | Access needed                                 |
| -------------------------- | --------------------------------------------------- | --------------------------------------------- |
| Back up an existing server | Server → **Backups** → **Create backup**            | `server.backups.create`                       |
| Restore an existing server | Server → **Backups** → **Restore**                  | `server.backups.restore`                      |
| Upload to a server         | Server → **Backups** → **Upload backup**            | `server.backups.create` on that server        |
| Recreate from an archive   | **Backups** or **Servers** → **Create from backup** | `servers.create` and destination Spark access |
| Store without a server     | Main **Backups** → **Upload backup**                | `servers.create`                              |
| Duplicate a current server | [Copies and transfers](/Campfire/server-transfers/) | `servers.create` and destination Spark access |
| Unpack ordinary files      | **Files** → **Extract**                             | `server.files.write`                          |

Check source permissions too. Creating from a stored archive requires
`server.backups.download`. Copying a current server requires `server.configure`
and, if including game files, `server.files.read`. For ordinary archives, see
[Extract an archive](/Campfire/server-files/#extract-an-archive).

**Uploads and server recreation require portable Campfire backups.** A data-only
snapshot can still restore its original server from that server's **Backups** tab.

## Choose a backup type

| Type               | Contents                                                   |
| ------------------ | ---------------------------------------------------------- |
| **Full server**    | The whole game-data directory                              |
| **Save data only** | Files and folders declared by the Ember's `savedata_paths` |

Choose a type for each manual backup or schedule. Save-data backups use the
latest Ember's save paths. Path changes apply to new backups without a sync
or restart.

**Full server** describes which files are included, not whether you can recreate
the server. For either type, complete any pending
[Ember review](/Campfire/servers/#apply-an-ember-update) **before** taking a
[portable backup](#portable-backups-and-recovery). Backups made while a review
is pending contain data only, without the settings needed for import.

## Create a backup

Check the paths you're backing up on the Spark host. **An included symbolic
link or special file** (such as a socket or named pipe) **fails the backup**
rather than being skipped. Move these entries out of the selected paths or
replace links with the actual files you need. Backups are limited to
**100,000 entries** and **100 GiB** before compression. See also
[copy and transfer limits](/Campfire/server-transfers/#space-and-archive-limits).

Wait for **Running** or stop the server before creating a backup.
You can still download existing backups during startup. Live backups copy files
as they are read; they do not flush in-memory game saves or provide an atomic
snapshot across files. Save the game first when possible, or stop it for a
consistent backup.

For a save-data backup, check that all required paths and at least one declared
path exist. Otherwise the backup fails. Missing optional paths are recorded in
the archive.

### Live progress

Track backups and restores in **Servers**. Use **Backups** to check whether an
archive has finished syncing to S3.

Byte counts measure work in the current phase. A percentage is available only
when the total is known. **100% does not mean the operation succeeded**:
validation or saving may still be underway. Wait for confirmation.

Measurements that remain unchanged for 30 seconds while you view them are marked
stale. This does not mean the operation succeeded or failed. Older Sparks may
show only the current phase.

Reopening the page lets you check progress but does not resume interrupted work.

### Scheduled backups

When creating a server, enable **Create a backup schedule** in **Backups** to
schedule recurring full backups. Choose a preset or a custom cron expression,
select a time zone, and check the next runs. Skip this option to leave backups
unscheduled. Use **Schedules** for one-off backups or to change the timing,
time zone, or backup type of an existing schedule.

Select **Stop server during backup** for a consistent snapshot. If the game
was running, Spark tries to restart it even if the backup fails. A stopped game
stays stopped. Check the [schedule history](/Campfire/schedules/) and server
status to confirm both the backup and restart, even if the panel restarted
during the job.

Set [retention](#off-host-storage-and-retention) separately. It applies to
manual and scheduled backups alike.

## Restore a backup

Review what will be replaced before confirming **Restore**. A full restore
replaces all game files. A save-data restore replaces only the captured paths,
including removing files added under those paths since the backup. Other
installed files remain in place.

**Only the browser automates stopping, restoring, and restarting a running
game.** If you use the API, stop the game first, wait for it to stop, then
request the restore. Start it separately after a successful restore if needed.

In the server's **Backups** tab, wait for **Running** or **Stopped** if the
game is starting. Restoring a running game also requires `server.operate`
and disconnects players. Clear **Restart server after restoring** to leave it
stopped. A game that was already stopped stays stopped.

**Keep the page open until the sequence finishes.** The browser starts each
step only after the previous one succeeds. A failed stop prevents the restore,
a failed restore leaves the game stopped, and a failed restart does not undo
a successful restore. If the connection drops, the current step may still
finish. Check the server state before retrying an unconfirmed step and the
console after startup.

For save-data restores, check the paths captured in the backup, even if the
Ember now lists different paths. On an empty server, install a compatible game
version before restoring a data-only save. A portable save-data backup installs
the game first if needed.

Allow enough space on Spark for the current game directory and its replacement
at the same time, even for a save-data restore. Restored files belong to the
server's runtime user. Only that user has access: `0600` for files and `0700`
for directories and executables.

## Portable backups and recovery

Portable backups include the server settings and complete Ember definition and
can come from another Campfire installation. **Store downloads privately.**
They include hidden passwords and tokens even though the import preview hides
those values.

Before relying on a downloaded backup for recovery, check that the compressed
archive fits the destination panel's
[`CAMPFIRE_MAX_UPLOAD_MIB`](/Campfire/configuration/#file-access-and-uploads)
limit (**1,024 MiB** by default). This applies to uploads for both existing
and new servers. Allow space on the panel for the archive and on the
destination Spark for a copy and the restored files.

**Restore to an existing server.** If the archive is on your computer, choose
**Upload backup** on that server's **Backups** tab. This stores it on the
server's Spark without keeping a separate panel copy. Choose **Restore**
separately, even before the first install if needed. The server keeps its
settings, ownership and access grants.

**Keep an independent archive.** Use **Upload backup** on the main **Backups**
page to keep a copy on the panel without creating a server. The uploader and
administrators can access it.

**Recreate a server.**

1. Choose **Create from backup** on a stored archive in **Backups**, or in
   **Servers** to upload one. Cancelling creation leaves a completed upload
   in the library.
2. Review the settings. If the panel has no matching Ember, an administrator
   must import the included one. **Only import from a trusted source:** the
   installer can run code. Recreating non-default hidden values also requires
   an administrator.
3. Select a destination Spark, allocate new host ports and set ownership and
   access. Source placement and grants aren't copied.
4. Wait for restoration to finish. A full backup skips the installer. A
   save-data backup installs the game before restoring saves. The new server
   stays stopped. Check its settings before starting it.

The new server gets its own backup copy. The original stays in the library
with its existing access rules.

## Name and pin snapshots

Renaming or pinning a snapshot in **Backups** requires `server.backups.create`.
You can do both while Spark is disconnected. Renaming changes the display name,
not the archive filename.

Pinned backups keep their existing local and S3 copies regardless of age or count
limits and do not consume the retention slots reserved for ordinary backups.
With S3 sync enabled, eligible pinned backups sync regardless of age. Unpinning
makes normal retention rules apply again, so the next cleanup may remove an
old copy. Independent archives do not expire when unpinned.

## Off-host storage and retention

Configure the S3 bucket, region, optional compatible endpoint, and credentials
on the panel using the [environment example](/Campfire/configuration/).
For Docker, add these settings to the Compose service; merely adding variables
to `.env` does not forward settings absent from `compose.yaml`.

Make sure the panel and Sparks can reach and trust the storage endpoint.
Enable **Background S3 sync** on each server you want to protect. Check
**Backups** for a completed S3 copy before relying on it. If sync fails,
the local copy is retained. Check the reported error and endpoint access.

Use `server.configure` to change backup policy. **Pin snapshots you need before
shortening retention**: changes affect existing and future unpinned backups.

- Set **Local retention** and **S3 retention** separately for each backup type.
  Frequent save-data backups won't displace full backups. Enable sync to set
  S3 retention.
- Choose custom limits to keep the latest copies up to a maximum age. Set
  either limit to zero to disable that limit.
- Choose a calendar preset instead to keep 3 or 7 daily copies, optionally
  adding 4 weekly and then 3 monthly copies to the 7 daily ones. Campfire keeps
  the newest backup in each qualifying UTC day, ISO week or month. One backup
  can cover several periods. A preset doesn't schedule backups or fill gaps.

For example, keep the latest three full backups locally and seven daily plus
four weekly full backups in S3. Turning sync off pauses uploads and automatic
S3 expiry without resetting the rules. Local cleanup and manual deletion still
work, and an S3 deletion already underway can finish.

## Server deletion and independent archives

Deleting a server removes its containers and game data but preserves its local
and S3 backups and their pins. These archives appear as **No server** and
**only administrators** can access them. Former server grants no longer apply.
Independent uploads remain available to their uploaders and administrators.
API token scopes and **View as** restrictions still apply.

**Before deleting a server:**

1. Update older Sparks first. Older versions may delete local backups with the
   server. Confirm you have a portable backup if you plan to recreate it.
2. Reconnect Spark if offline. Campfire must be able to check its local
   backups before deleting the server.
3. If the server was never installed, finish any pending Ember review. An
   installed server can be deleted without applying pending changes.

If deletion is interrupted, check Spark and S3 availability and retry server
deletion. While deletion is pending, retention and conflicting operations
remain paused.

**Free storage or remove a Spark.** Independent archives never expire
automatically. They continue to occupy panel, Spark or S3 storage. A Spark
cannot be removed while it holds independent local backups.

1. In **Backups**, search by archive ID, Spark name or Spark ID. Use
   `spark:<id>` for an exact match, including **No server** archives. The
   Spark removal error supplies this filter.
2. Download and verify anything you need elsewhere. **Library deletion also
   removes S3 copies.**
3. Unpin and delete unneeded archives. If deletion fails, restore access to
   the unavailable storage and retry to remove the remaining copies. Then
   retry Spark removal.

If Campfire cannot locate an older local archive, recover it from the original
host or download its S3 copy. If a completed panel upload is missing from the
library, check the panel state's `backups/` directory and reimport the file.
Do not clear this directory as temporary storage.

Game snapshots do not replace backups of the panel database, upload library
and node identities. See [Backup and disaster recovery](/Campfire/operations/backups/).
