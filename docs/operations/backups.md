---
title: Backup and disaster recovery
description: Back up the panel and game hosts together and restore them after a failure or rollback.
---

To recover a single world or game, use [game backups](/Campfire/server-backups/).
To rebuild an installation, preserve both the panel and its Sparks.

## What to preserve

Keep an off-host copy of:

- The panel database and its persistent state directory, including the Spark signing authority, encrypted integration credentials, and finalized backup-library uploads in `backups/`
- Deployment settings, including Compose files and overrides, `.env`, service environment files, and any separately mounted certificates, private keys or credentials. Protect these copies as secrets.
- Each Spark's identity, runtime metadata, game data, and backup archives
- Any separately configured S3 backups and their retention settings

Before upgrading, stop the panel and take a consistent database and state backup. For SQLite, copying only a live database file can omit WAL contents. For PostgreSQL, back up the database as well as the panel state directory.

Discord delivery identities are stored in the database, while the token files
and encryption key live in `integration-secrets` under the panel state directory.
Restore them together; see [Discord backup and recovery](/Campfire/discord/#back-up-and-restore).
For [panel plugins](/Campfire/plugins/#execution-and-recovery), restore `plugins/` and
`plugin-secrets/` with the matching database backup before starting the panel.

### Btrfs host snapshots

Suppose `/var/lib/spark/runtime/survival/data/world` holds a Minecraft world.
Spark creates `survival/data` as a Btrfs subvolume to give that server its own
disk quota. In a snapshot of the parent subvolume, `survival/data` appears as
an empty directory. The world stays on the live host and is missing from that
snapshot. [Btrfs nested subvolumes and snapshots](https://btrfs.readthedocs.io/en/latest/btrfs-subvolume.html#nested-subvolumes)

- **Using host snapshots.** Stop the games and let installs, transfers and restores
  finish. Use `sudo btrfs subvolume list -a /var/lib/spark/runtime` to list
  the filesystem's subvolumes and identify each `runtime/<server-id>/data`
  path (adjust for a custom state directory). Snapshot the
  parent and each server's data subvolume, and include them all in off-host
  replication. During recovery, restore the parent and each writable data subvolume
  at its original path before starting Spark. Verify a known world or save file.
- **Using Campfire backups.** Resolve any pending [Ember value review](/Campfire/servers/#apply-an-ember-update)
  **before** creating a **Full server** backup. Otherwise the backup contains
  game data but lacks the settings needed to upload it to a new installation.
  Keep a copy off-host. Restore each archive through the panel and keep the panel database
  and Spark identity backups described above. [Portable backups and recovery](/Campfire/server-backups/#portable-backups-and-recovery)

## Restore an installation

1. Let active operations finish and stop the affected games in the panel.
   **Stopping Spark does not stop Docker containers.** If the panel is unavailable,
   stop the games on their hosts. Verify they are stopped before replacing files.
2. Stop the panel, then stop the Spark service on each affected game host
   (`sudo systemctl stop spark`). For a rollback, use the release that matches
   the pre-upgrade backup. Keep the current data separate until verification.
3. Restore the deployment settings, mounted credentials, panel database and
   state directory from the **same backup**. Include the signing authority and
   the keys for authenticators, integrations and plugins. Preserve ownership
   and permissions.
4. Restore each affected Spark's identity, runtime data and game files to their
   original paths. On Btrfs, include the [nested subvolumes](#btrfs-host-snapshots).
5. Start the panel, then the Spark services (`sudo systemctl start spark`).
   Check sign-in, each host's connection and access to backup storage. If you
   used portable archives instead of host snapshots, [restore them through the panel](/Campfire/server-backups/#portable-backups-and-recovery)
   now. Verify a known save file. Review scheduled work and
   [plugin activity](/Campfire/plugins/#execution-and-recovery) for work that
   may run again after a restore.
