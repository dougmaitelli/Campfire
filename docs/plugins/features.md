---
title: Plugin features
description: Choose plugin permissions, event filters, manual and scheduled actions, webhooks, settings and browser pages.
---

A plugin can subscribe to [events](#event-selection), expose [named actions](#named-actions) or add [browser pages](#plugin-pages). Combine these features in your [manifest](/Campfire/plugins/manifest/). Each event or action invokes the WebAssembly handler once per attempt. Opening a page runs only its bundled browser code.

Use the [Plugin API](/Campfire/plugins/api/) to implement the features you declare. For complete projects, see [Plugin examples](/Campfire/plugins/examples/).

## Permissions

Declare only the permissions your plugin needs. An administrator [reviews the grants](/Campfire/plugins/#what-approval-grants) before enabling the plugin. Subscribing to a server event does not grant permission to control the server.

- **Read server data.** Request `servers.read` for basic information. Metrics, settings and game state each have their own [read permission](/Campfire/plugins/api/#read-server-information).
- **Keep state.** Use `storage` to [save private data](/Campfire/plugins/api/#store-state) between invocations. All assigned servers share the same storage.
- **Send messages.** Use `notifications.send` for [inbox notifications](/Campfire/plugins/api/#notify-server-viewers). To [call an external service](/Campfire/plugins/api/#send-requests-and-report-the-outcome), request `http` and list its hosts in `network.hosts`.
- **Operate a server.** Request `servers.power` for power controls or `servers.backup` for full backups. The panel checks [server operation requests](/Campfire/plugins/api/#request-a-server-operation) before acting on them.

A handler cannot run shell commands or contact Spark directly.

## Event selection

Choose an event permission for each category you need. Use `subscriptions` to narrow which events run your handler.

| Permission       | Category        | Event type                            | Fields in `data`                                               |
| ---------------- | --------------- | ------------------------------------- | -------------------------------------------------------------- |
| `events.power`   | `power`         | `server.<state>`, `server.restarted`  | `state`, `previous_state`                                      |
| `events.power`   | `power`         | `<action>.<result>`                   | `action`, `state`, `operation_id`                              |
| `events.backups` | `backup`        | `backup.<result>`, `restore.<result>` | `action`, `state`, `operation_id`, `backup_mode` (backup only) |
| `events.game`    | `game`          | Publisher-defined                     | Publisher-defined, without media                               |
| `events.alerts`  | `console_alert` | `console.alert`                       | `severity`, `phase` (no evidence or raw logs)                  |

Use exact types such as `server.running` or `restart.failed`, not wildcards.

- `<state>` is `running`, `stopped`, `exited`, `dead` or `paused`. `server.restarted` means the server was running in both samples but its start time changed.
- `<action>` is `start`, `stop`, `restart`, `kill`, `install`, `update`, `update_runtime` or `reinstall`.
- `<result>` is `succeeded`, `failed`, `interrupted` or `skipped`. For operation results, `data.state` contains this result, not the server's power state.

An empty array **does not turn off events**:

- Omit `subscriptions` or set it to `[]` to receive events from every permitted category. A nonempty list limits delivery to the listed categories. List each category once and request its permission.
- Within a category, omit `rules` or set it to `[]` to receive every event in that category. With a nonempty list, at least one rule must match, and **all** conditions in that rule must match. An omitted or empty `type` matches any type; a nonempty type matches exactly.

For example, `{"fields":{"state":"failed","operation_id":""}}` matches an event whose `data.state` is `failed` and whose `data.operation_id` exists. See the [subscription schema](/Campfire/plugins/manifest/#subscriptions) for matching rules and limits.

## Named actions

Each [action](/Campfire/plugins/manifest/#actions) runs against one server assigned by an administrator. Actions do not subscribe to events or grant extra access to the host. Choose one or more triggers:

- `manual` lets anyone with `server.plugins.run` on an assigned server invoke the action directly. Use a clear description of its effects. This includes any external writes made with the installation's credentials. Campfire separately checks the caller's native permissions for power and backup requests.
- `schedule` lets an administrator create a one-off or recurring schedule.
- `webhook` lets a service send a [signed callback](/Campfire/api/administration/#plugin-webhooks). No additional permission or outbound `http` access is required.

### Schedules

An action can suggest a time with `suggested_cron`. Installing or enabling a plugin never creates schedules. An administrator [creates the schedule](/Campfire/schedules/#plugin-actions) and chooses the timing and time zone.

With `manual` and `schedule`, administrators can also use **Run now** on the schedule. This is a `manual` invocation with a schedule ID. Unlike a direct manual action, it uses the plugin approver's permissions for [server operations](/Campfire/plugins/#server-actions).

See [Backup digest](/Campfire/plugins/examples/#backup-digest) for a plugin that combines event subscriptions with manual and scheduled runs.

### Webhooks

To accept the [example callback](/Campfire/api/administration/#plugin-webhooks), include this entry in the `actions` array of the `community.deploy` manifest:

```json
{
  "id": "release",
  "name": "Process release",
  "triggers": ["webhook"]
}
```

Campfire authenticates the sender before queuing the invocation. The administrator sets `_webhook_secret` on the installation. Do not declare it in `settings`; neither the key nor request headers are available to the plugin. The sender receives an asynchronous acknowledgement, not the return value of `handle`. Do not copy sensitive payloads into messages, storage or outbound requests.

See [Handle a webhook](/Campfire/plugins/api/#handle-a-webhook) for the request data available to the handler.

## Settings

Declare [settings](/Campfire/plugins/manifest/#settings) to let an administrator configure the installation without rebuilding the package. The handler reads each value through [`setting.<key>`](/Campfire/plugins/api/#read-input). All assigned servers share the same settings. Browser pages cannot read them.

All configured values are read as text: `string`, `secret`, `boolean` (`true` or `false`) or `integer` (signed decimal 64-bit). Each value must be nonblank UTF-8 without NUL and at most 4,096 bytes. A secret is protected at rest and hidden from panel readback, but the plugin **can read its plaintext**. Do not copy it to storage or expose it in error messages. Keep setting keys and types stable across releases and design storage formats to survive rollback.

See [Telegram](/Campfire/plugins/examples/#telegram) for a plugin that uses both a secret and a text setting.

## Plugin pages

Declare [pages](/Campfire/plugins/manifest/#pages) with the `ui.pages` permission to add your own HTML to the panel. See [Game club](/Campfire/plugins/examples/#game-club) for a plugin that combines a sidebar page, a server tab and a manual action.

Pages require the user's own browser session. API tokens and **View as** cannot open them.

- `sidebar` is visible to all signed-in users. It has no server context.
- `server` appears as a tab for viewers of assigned servers. Opening a tab
  neither grants access to the console stream nor authorizes manual actions.

Put final browser assets in `ui/`, not framework sources. Use up to 64 files,
4 MiB in total, at most 1 MiB per file and 256 KiB per HTML entry. Paths up
to 240 bytes use `/` and ASCII letters, digits, `_`, `-` and non-leading dots.
Every `.html` file must be declared. Use UTF-8 for HTML, JS, CSS and SVG.
The packager includes nested assets without adding directory entries.

Campfire resolves relative script, stylesheet, icon, image and font preload
references within `ui/` into data URLs. Use `.js`, `.mjs`, `.css`, `.png`,
`.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.svg`, `.woff`, `.woff2`, `.ttf`
or `.otf`. Each resolved document must fit 4 MiB. Bundle imports, fonts and
other dependencies inside JS and CSS rather than loading them at runtime.
Inline scripts and styles work. Use fragment links such as `<a href="#details">`
to jump within the page. Do not use external URLs, URL suffixes on bundled
assets, `srcset`, `<base>`, embedded frames or `http-equiv`.

The panel selects the plugin, server and revision. The page cannot supply its
own target, read settings or secrets, or access an unrestricted panel API.
Pages run in opaque-origin sandboxed iframes. The container's content security
policy blocks remote scripts, fetches, nested network frames and form submissions.
The WebAssembly `http` permission does not grant browser network access.
Treat data shown in the page as visible to its audience, and never put
credentials in bundled assets.

Use the [browser API](/Campfire/plugins/api/#browser-api) to read the page context, display server information and request manual actions.
