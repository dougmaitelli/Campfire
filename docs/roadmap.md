---
title: Roadmap
description: Planned improvements to Campfire.
---

Features we want to add to Campfire. This list is not a release schedule;
scope and order may change.

## Backups

- [ ] **Storage-efficient backups** — Evaluate Restic and Kopia for sharing unchanged
      data across restore points, and Btrfs/ZFS snapshots for fast local recovery.
      Preserve existing local and S3 backup and restore workflows. Same-host snapshots
      are not a substitute for off-host backups.

## Panel plugins

See [Panel plugins](/Campfire/plugins/) for current capabilities and permissions.
New features should not grant existing plugins additional access without approval.

- [ ] **Form extensions** — Let plugins add fields to existing forms, such as
      server configuration.
- [ ] **Authentication providers** (longer term) — Allow additional sign-in
      providers with explicit account linking and a local administrator recovery path.

## Automation

- [ ] **Event-triggered actions** — Run one action on a server when a matching event
      occurs. For example, restart the server when a specific error appears in its log.
      Check permissions when the action runs and use a cooldown so repeated log lines
      don’t trigger a restart loop.
