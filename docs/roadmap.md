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

[Panel plugins](/Campfire/plugins/) currently run on server events. Each item
below is a separate extension. Existing plugins should keep working without
gaining access to new data or actions.

### Data and scheduling

- [ ] **Scheduled runs** — Let operators run a plugin periodically, even when no
      server event occurs. Support polling and notification digests without
      overlapping runs or replaying every missed interval after downtime.
- [ ] **More server information** — Let plugins request read access to resource
      metrics, player counts, game versions and selected non-secret settings.
      Approve each kind of data separately for selected servers.
- [ ] **Multi-step HTTPS requests** — Support workflows such as exchanging a
      token and then calling an API. Bound requests, bytes and time across the
      whole run, and avoid repeating a completed write after a later failure.

### Panel interaction

- [ ] **Dashboard widgets** — Display plugin data as values, tables or charts
      using Campfire components. Respect each viewer’s server access.
- [ ] **Plugin pages** — Let plugins compose dedicated views and forms from
      panel components, without running plugin-supplied browser code.
- [ ] **User-invoked actions** — Let users run a plugin operation on demand
      and see its result. Check both the user’s access and the plugin’s grants.
- [ ] **Inbox notifications** — Let plugins send messages to authorized
      recipients in Campfire, with rate limits and a clear plugin identity.

### External services and privileged operations

- [ ] **Inbound webhooks** — Accept authenticated callbacks for interactive
      bots and external services. Limit request size and rate, and prevent
      replayed requests from triggering duplicate work.
- [ ] **Server actions** — Let plugins request approved operations such as
      restarts or backups through Campfire’s automation controls, with permission
      checks, cooldowns and an audit trail.
- [ ] **Server file access** — Support tasks such as mod installation and file
      synchronization with separate read and write grants for selected paths.
- [ ] **Authentication providers** — Allow additional sign-in providers with
      explicit account linking and a local administrator recovery path.

## Automation

- [ ] **Event-triggered actions** — Run one action on a server when a matching event
      occurs. For example, restart the server when a specific error appears in its log.
      Check permissions when the action runs and use a cooldown so repeated log lines
      don’t trigger a restart loop.
