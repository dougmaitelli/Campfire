---
title: Upgrading Campfire
description: Prepare for an upgrade, update a Docker Compose or binary installation, and handle migration errors.
---

Upgrading an existing panel? Follow the checklist below. To recover instead,
see [Backup and disaster recovery](/Campfire/operations/backups/) or
[Administrator recovery](/Campfire/operations/administrator-recovery/).

## Before upgrading

1. Review the [release notes](#panel-update-notices) and [back up the installation](/Campfire/operations/backups/#what-to-preserve).
2. Choose [history retention](/Campfire/operations/audit/#history-retention-when-upgrading) **before starting
   the new panel**. Cleanup starts immediately and includes existing records.
   To keep all inbox messages, set `CAMPFIRE_NOTIFICATION_RETENTION_DAYS=0`.
   With Compose, pass overrides through the
   [service environment](/Campfire/configuration/#optional-compose-settings);
   adding an unused variable to `.env` has no effect.
3. Follow the [Docker Compose](#docker-compose-upgrades) or
   [binary](#binary-upgrades) instructions, then [update Sparks and verify
   the installation](#after-upgrading-the-panel).

## Docker Compose upgrades

Set `CAMPFIRE_VERSION` in `.env` to the release tag you want. The supplied
Compose file defaults to `latest`. If you used `-f` at installation, repeat
the same files in the same order for **both** commands. Omitting
`compose.agent-tls.yaml`, for example, can disconnect Sparks that trust your
custom certificate.

For the default Compose setup:

```sh
docker compose pull
docker compose up -d
```

Do not use `docker compose down -v` during upgrades: it deletes persistent volumes.

## Binary upgrades

Stop the relevant service, replace its binary with the verified release, and
restart it. Preserve the previous binary until verification succeeds.

## After upgrading the panel

1. Check panel health and sign in. Confirm that Sparks reconnect.
2. **Update Sparks before deleting servers.** Older Sparks may delete backups
   along with the server. Wait for active operations and transfers to finish,
   then use [**Sparks → Update**](/Campfire/spark-agent/#maintenance) where
   available. If a Spark needs an update but can't update remotely,
   [replace its binary manually](#binary-upgrades).
3. Check Spark connections and your games before discarding the pre-upgrade backup.

## Recovery and rollback

Campfire checks and upgrades the database at startup in a transaction on
SQLite or PostgreSQL. If startup reports an unsupported or incomplete schema,
stop and check the database and release you selected. For conflicting OIDC
links, see [Duplicate OIDC subjects during upgrade](#duplicate-oidc-subjects-during-upgrade).

To roll back, [restore the matching pre-upgrade database and state](/Campfire/operations/backups/#restore-an-installation). Never run an older binary against the upgraded database.

## Duplicate OIDC subjects during upgrade

Campfire migrates existing links, sessions and push subscriptions automatically
when they belong to one provider. [Moving the same provider to a new URL](/Campfire/authentication/oidc/#change-the-issuer-url)
does not require relinking accounts.

If `oidc_identities` contains more than one issuer or multiple subjects for a
user, startup stops and rolls back the migration rather than mixing accounts.
Stop Campfire and back up the database. Check the old links against the
configured provider's records. Keep only links for that authority, with one
subject per user. Ensure an administrator can still sign in before proceeding.
In one database transaction, delete each obsolete row by its exact `user_id`,
`issuer`, and `subject`, and increment `users.credential_version` by one for
each affected user ID. Commit the transaction, then restart Campfire.
This invalidates all existing browser sessions and personal API tokens for
the affected account. Check that each affected account still has a retained identity or a usable local password.
After signing in again, issue replacement tokens as needed.

## Panel update notices

Campfire checks GitHub for newer stable releases at startup and hourly, even
when no administrator is signed in. Development builds skip this check.
Administrators see a link to the release notes when an update is available.
Reviewing the notes does not install the update. Follow the [checklist](#before-upgrading) when ready.

After an upgrade, the first active administrator (the enabled administrator
with the lowest account ID) sees **What's new** the next time they open the
panel. Select **Got it**, use the close button or press **Escape** to dismiss
the notes for this release across all browsers and devices. Refreshing the
page doesn't dismiss them. If you close the tab without dismissing the notes,
another tab can show them after the two-minute reservation expires.

Official releases include the notes, so reading them doesn't require a GitHub
connection. New installations, restarts, downgrades and development builds
don't trigger the popup. If the previous build had an unrecognized version
label, the first official release shows its notes.
