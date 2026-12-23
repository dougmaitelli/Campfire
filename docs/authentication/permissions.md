---
title: Permissions reference
description: Compare server permissions, their prerequisites, and the presets for server access roles.
---

Use these grants when [sharing a server](/Campfire/authentication/#give-someone-access-to-a-server)
or narrowing [API token scopes](/Campfire/authentication/tokens/). Server roles
apply only to assigned servers. A token cannot grant access its owner lacks.

## Permission hierarchy

Each child requires its parent and all of that parent's ancestors:

```text
server.view
├── server.plugins.run
└── server.console.read
    └── server.operate
        ├── server.console.write
        ├── server.configure
        ├── server.reinstall
        ├── server.files.read
        │   └── server.files.write
        │       └── server.files.delete
        ├── server.backups.read
        │   ├── server.backups.create
        │   ├── server.backups.restore
        │   ├── server.backups.download
        │   └── server.backups.delete
        ├── server.schedules.read
        │   ├── server.schedules.manage
        │   └── server.schedules.run
        └── server.delete
```

| Grant                     | Access and prerequisites                                                                                          |
| ------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `server.view`             | Overview, status, resource metrics/history, game events/media, and permission-filtered Activity                   |
| `server.plugins.run`      | Run all current and future manual plugin actions on this server; browser sessions only                            |
| `server.console.read`     | Read logs; requires server viewing                                                                                |
| `server.operate`          | Initial installation, power controls, saved-configuration sync, and log-alert dismissal; includes console reading |
| `server.console.write`    | Send console commands; requires operation                                                                         |
| `server.files.read`       | Browse, read, and download files, including SFTP; requires operation                                              |
| `server.files.write`      | Create directories, upload, edit, move, rename, archive, extract, and chmod; includes file reading                |
| `server.files.delete`     | Delete files; includes file writing                                                                               |
| `server.backups.read`     | List backups; requires operation                                                                                  |
| `server.backups.create`   | Create, import, rename, and pin/unpin backups; requires backup listing                                            |
| `server.backups.restore`  | Restore backups; requires backup listing and inherits operation                                                   |
| `server.backups.download` | Download backup archives; requires backup listing                                                                 |
| `server.backups.delete`   | Delete backups; requires backup listing                                                                           |
| `server.configure`        | Server settings, backup policy, and per-server Discord integrations; requires operation                           |
| `server.reinstall`        | Game update and reinstallation, including clean installation; requires operation                                  |
| `server.delete`           | Delete the server; requires operation                                                                             |
| `server.schedules.read`   | View schedules and execution history; requires operation                                                          |
| `server.schedules.manage` | Create, edit, enable, and delete schedules; requires schedule reading and the scheduled action's grant when used  |
| `server.schedules.run`    | Run schedules and retry executions; requires schedule reading and the scheduled action's grant when used          |

Reinstallation and backup restoration do not require file-browser grants. Clean
reinstallation uses `server.reinstall`, not file deletion. File, backup, and
server deletion are separate grants.

## Permission presets

Presets are starting points, not roles you can assign. In **Roles**, create
or edit a server access role, apply a preset, adjust the grants and save.
Applying a preset replaces the selection with the listed grants and their
prerequisites.

| Preset               | Selected grants                                                                                                                               |
| -------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| Log viewer           | `server.console.read`: logs and live console output                                                                                           |
| Basic operator       | `server.operate`: initial installation and basic power controls, with console reading                                                         |
| Backup maintainer    | `server.backups.create`, `server.backups.restore`, and `server.backups.download`, with backup viewing and operation; excludes backup deletion |
| Server administrator | Every server grant except `server.delete`; includes file and backup deletion                                                                  |

Server administrator applies only to assigned servers. It does not grant
platform administration, ownership, or permission to change server access grants.
The built-in platform **Admin** role retains exclusive platform administration,
including Sparks, users, roles, Embers, global Discord connections, server ownership
reassignment, and transfers between Sparks. There is no separate sharing grant.

Basic operator grants only overview access, console reading, and basic operation.
The built-in **Operator** role has broader grants: console commands, file
management including deletion, backup viewing, creation, restoration and
downloading, and schedule viewing.

## Permissions for related features

- **Activity:** `server.view` permits opening Activity and reading game events and
  media. Manual operation history additionally requires `server.operate`;
  scheduled operation history requires `server.schedules.read`. Job details and
  notification actions are filtered by their corresponding permissions, so
  overview access does not expose every entry or action.
- **Ember updates:** `server.configure` permits editing saved server settings, but
  applying an updated Ember definition requires the platform
  `servers.manage_all` permission. See [server configuration](/Campfire/servers/).
- **Discord:** per-server integration settings require `server.configure`.
  Setting up global Discord connections requires Admin access; an API token must
  also have full-access scope. See [Discord integration](/Campfire/discord/).
- **Panel plugins:** [plugin management](/Campfire/plugins/) requires an Admin
  browser session, including plugin schedules, execution history and retries.
  [Direct manual actions](/Campfire/plugins/#delegate-manual-actions) require
  `server.plugins.run` on the selected server. Power and backup requests also
  require `server.operate` or `server.backups.create`, respectively. Tokens
  and **View as** cannot manage plugins, open their pages or run their actions.
  [Sidebar pages](/Campfire/plugins/#plugin-pages) are for all signed-in users;
  server tabs require `server.view` on an assigned server. Each plugin
  needs approval for its permissions and network hosts. Administrators grant
  access to individual servers by saving the server selection.
  [Webhook actions](/Campfire/api/administration/#plugin-webhooks) authenticate
  senders separately with a signing key for that installation.
- **Copies:** creating a copy requires `servers.create`, source
  `server.configure`, and provisioning access on the destination Spark. Including
  game files also requires source `server.files.read`.
- **Transfers:** moving an existing server to another Spark requires both
  `sparks.manage` and `servers.manage_all`; ownership or server operation grants
  alone are insufficient. See [copies and transfers](/Campfire/server-transfers/)
  for job permissions and recovery.
