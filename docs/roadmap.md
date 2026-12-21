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

[Panel plugins](/Campfire/plugins/) can respond to server events. Administrators
can also schedule declared actions or run them on demand. Plugins can request
read access to metrics, game state (including player counts and any published
game version) and selected non-secret settings for assigned servers. Existing
plugins should keep working without gaining access to new data or actions.
Plugins can make up to five HTTPS requests per execution, for example to
exchange a token and then call an API. With explicit approval they can
also [notify server viewers](/Campfire/plugins/#inbox-notifications) in Campfire.

### Available now

- [x] **[Inbound webhooks](/Campfire/api/administration/#plugin-webhooks)** — Queue
      plugin actions from signed callbacks with size, rate and replay limits.
- [x] **[Server actions](/Campfire/plugins/#server-actions)** — Request approved
      power operations or backups with permission checks, a cooldown and server activity records.
- [x] **[Delegated actions](/Campfire/plugins/#delegate-manual-actions)** — Grant
      users and roles access to all manual plugin actions on selected servers.
      Power and backup requests also require the caller's normal server permissions.

### Later: Panel extensions

Plugins will describe their views and fields using a shared format. Campfire
will render them with native panel components, enforce the viewer’s permissions
and keep plugin-supplied JavaScript out of the browser.

- [ ] **Custom pages** — Add plugin-defined pages to the sidebar for dedicated
      views and forms.
- [ ] **Server console tabs** — Let plugins add tabs that show data and actions
      for the selected server.
- [ ] **Form extensions** — Let plugins add fields to existing forms, such as
      server configuration.

### Longer term

- [ ] **Authentication providers** — Allow additional sign-in providers with
      explicit account linking and a local administrator recovery path.

## Automation

- [ ] **Event-triggered actions** — Run one action on a server when a matching event
      occurs. For example, restart the server when a specific error appears in its log.
      Check permissions when the action runs and use a cooldown so repeated log lines
      don’t trigger a restart loop.
