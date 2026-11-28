---
title: Roadmap
description: Planned improvements to Campfire.
---

Features we want to add to Campfire. This list is not a release schedule;
scope and order may change.

## Internationalization

- [ ] **Backend internationalization (i18n)** — Support localized user-facing
      messages from the backend, including errors and notifications.

## Notifications

- [ ] **PWA push notifications** — Receive server alerts through browser push
      notifications, including in the installed app, without keeping the panel open.

## Game console

- [ ] **Uptime graph** — Show the server's availability history alongside its
      current status in the game console.
- [ ] **Secondary and optional game-state fields** — Distinguish primary readings
      from secondary details and allow optional fields to be shown or hidden.
- [ ] **Command snippets and history** — Save named commands and review an auditable
      history filtered by permission. Redact sensitive values and confirm before resending.
- [ ] **Container image pull progress** — Show download and extraction progress by
      layer, with an overall total when the size is known.
- [ ] **Pop-out console** — Explore opening the console in a separate window without
      bypassing permissions or connection limits.

## Backups

- [ ] **Calendar-based retention** — Keep daily, weekly, monthly, or yearly backups
      and optionally organize them into named groups. Preview which backups would be
      deleted when retention periods overlap, preserve pins, and keep separate rules
      for full and save-data backups in local and remote storage.
- [ ] **Storage-efficient backups** — Evaluate Restic and Kopia for sharing unchanged
      data across restore points, and Btrfs/ZFS snapshots for fast local recovery.
      Preserve existing local and S3 backup and restore workflows. Same-host snapshots
      are not a substitute for off-host backups.

## File management

- [ ] **Editor tabs** — Keep several server files open and switch between them while editing.
- [ ] **File search and inspection** — Search names and contents within scan limits,
      preview files, verify checksums, and see which files consume disk space.
- [ ] **Bulk file changes** — Preview bulk renames and apply permission changes recursively.
- [ ] **Archive browsing** — Inspect the contents of ordinary archives in the file
      browser without extracting them. This does not include backup-library archives.

## Security and access

- [ ] **API access controls** — Restrict tokens to allowed IP ranges (CIDRs) and
      configure rate limits by endpoint group.
- [ ] **SFTP improvements** — Expand SSH-key authentication and support safely
      resuming interrupted transfers through the existing SFTP gateway.
- [ ] **Path-based permissions** — Restrict access to files and directories consistently
      across the file browser, SFTP, archive operations, search, copy, and history.

## Ember definitions

- [ ] **Git-backed Ember repositories** — Browse available definitions, see which are
      installed or have updates, and review changes before importing them. Syncing a
      repository should not install definitions or restart games.

## Automation

- [ ] **Event triggers and workflows** — Trigger existing actions from events and
      link steps with waits, timeouts, conditions, and failure handling. Keep simple
      schedules available and check permissions when each action runs.

## Fleet operations

- [ ] **Spark diagnostics** — Give authorized operators access to recent Spark logs,
      host resource metrics, clock and connection diagnostics, and backup outcome summaries.
- [ ] **Bulk fleet actions** — Run copy, transfer, and configuration operations across
      servers and see which succeeded, failed, or need a retry.
- [ ] **Personal action history** — Let users review their own recent actions with
      explicit visibility and retention limits.

## Server lifecycle

- [ ] **Configurable restart policies** — Let administrators choose when servers
      restart automatically, including after crashes or unexpected exits.

## Appearance

- [ ] **Theme system** — Support switching between visual themes across the panel.
- [ ] **Custom themes** — Allow users to create and apply their own themes on top
      of the theme system.
