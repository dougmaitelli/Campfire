---
title: Roadmap
description: Planned improvements to Campfire.
---

Features we want to add to Campfire. This list is not a release schedule;
scope and order may change.

## Notifications

- [ ] **PWA push notifications** — Receive server alerts through browser push
      notifications, including in the installed app, without keeping the panel open.

## Server runtime

- [ ] **Update runtime image** — Let operators refresh a server’s runtime without
      rerunning the game installer. Pull before stopping; if the pull fails or the
      image is unchanged, leave the server alone. When the image changes, keep the
      existing data volume and preserve the server’s running or stopped state.
      Track the selected image ID per server so another server pulling the same
      tag cannot silently change the runtime on restart.

## Backups

- [ ] **Storage-efficient backups** — Evaluate Restic and Kopia for sharing unchanged
      data across restore points, and Btrfs/ZFS snapshots for fast local recovery.
      Preserve existing local and S3 backup and restore workflows. Same-host snapshots
      are not a substitute for off-host backups.

## Extensibility

- [ ] **Plugin support** — Define how operators can install, enable, disable, and
      remove Campfire extensions, including what each plugin is allowed to access.

## Automation

- [ ] **Model Context Protocol (MCP) server** — Let LLM clients inspect and control
      Campfire through tools that respect the connected user’s permissions.

- [ ] **Event-triggered actions** — Run one action on a server when a matching event
      occurs. For example, restart the server when a specific error appears in its log.
      Check permissions when the action runs and use a cooldown so repeated log lines
      don’t trigger a restart loop.
