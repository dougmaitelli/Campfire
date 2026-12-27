---
title: Panel plugins
description: Install, approve, schedule, and troubleshoot panel plugins.
---

A panel plugin can receive selected server events, run on a schedule or respond
to a manual request or signed webhook. A plugin can also add sidebar pages
and server console tabs or offer [sign-in](#sign-in-providers). It runs in Campfire, not on Spark or inside a game.
You don't need to restart the panel. Discord and Apprise
continue to work independently.

To build your own package, follow the [plugin development walkthrough](/Campfire/plugin-development/).

## Install and approve

Use an administrator session, not an API token or **View as**. Get a
`.campfire-plugin` file from a source you trust and check its origin and
checksum independently. The publisher supplies the name, author and description.
Campfire does not verify the publisher's identity.

1. **Preview.** Open **Plugins → Install plugin** and select the file under
   **Plugin package**. Campfire checks it and shows a preview without installing
   or running it. Review the ID, version, pages, actions, permissions and hosts.
2. **Install.** Choose **Install plugin** in the preview. The plugin opens
   in **Overview** and stays disabled until you approve it.
3. **Configure.** In **Settings**, enter any required values, select the
   servers to assign and choose **Save changes**. New servers are never
   assigned automatically. A sidebar-only plugin needs no server assignments;
   if there's no **Settings** tab, go straight to **Permissions**.
4. **Approve.** In **Permissions**, check the selected servers, permissions
   and network hosts. Choose **Enable plugin**, then **Approve and enable**
   in the confirmation dialog. Event subscriptions take effect immediately.

Secret fields are write-only. The panel accepts single-line secrets; use the
[configuration API](/Campfire/api/administration/#plugin-configuration) for
credentials containing line breaks.

You can change server assignments, settings and credentials while the plugin is
enabled. **Save changes** grants access to the selected servers immediately.
With no servers selected, the plugin stays enabled but receives no events.

**Before you remove a server assignment:** saving cancels that server's queued
work, pauses its plugin schedules and permanently discards saved inputs for
its failed runs. Reassigning the server won't restore those retries. Other
servers are unaffected. Requests already sent may still arrive. Starting
server deletion also removes the assignment, even if deletion needs a retry.

To pause the plugin on **all** servers temporarily, disable it instead.
This cancels queued work and pauses schedules but keeps inputs for eligible retries.

Settings and credentials are shared across all assigned servers. Queued runs
use the settings in effect when execution starts, so changing a destination can
redirect pending messages. Disable the plugin first to discard queued work.

## Sign-in providers

Approving `auth.provider` lets the named OpenID Connect issuer sign in users
who [explicitly link their accounts](/Campfire/authentication/oidc/#plugin-sign-in),
including administrators. Verify the issuer and tenant independently. The plugin
name alone is not proof of ownership. This permission applies to the whole panel,
even with no servers assigned.

1. Set `CAMPFIRE_PUBLIC_URL` to the panel's HTTPS origin. For local development,
   HTTP on loopback is also supported. No built-in OIDC configuration is required.
2. Register a client at the declared issuer. Use the exact callback shown in
   **Settings**, for example `https://panel.example.com/api/v1/auth/plugins/example.login/callback`.
   Campfire uses the configured origin, not the address in your browser. For
   example, `https://Panel.example.com:443/` produces the callback above.
   Enable the authorization code flow with PKCE (S256) and the `openid` scope.
3. Save the client ID and, for a confidential client, its secret. Review the
   issuer and permissions and enable the plugin. Campfire discovers the provider
   on first use, not at startup. Only Campfire handles the login and credentials.

If the callback is missing, check `CAMPFIRE_PUBLIC_URL` and restart Campfire
with the corrected value. If the URL is unset or uses HTTP on a private LAN,
users cannot sign in or link accounts through the plugin. You can still configure
and enable its other features. If the callback changes, update the registered
redirect URI at the issuer before users sign in.

**Saving any configuration change on an enabled provider signs out everyone
using that provider and revokes their push subscriptions**, even if you only
change a server assignment. This can include your own session. Disabling the
plugin has the same effect. Local logins are unaffected. Re-enabling the same
plugin, issuer and client restores the links.
Changing the issuer or client ID requires fresh links for that new combination.
Uninstalling removes the plugin's links.

If the administrator who approved the plugin is disabled, demoted or deleted,
Campfire hides the provider and revokes its browser sessions and push
subscriptions. Another administrator can disable the plugin, review its access
and enable it again to take over approval. Restoring the original administrator
can make the provider available again, but it never restores revoked sessions
or pending sign-ins.

A provider that redirects discovery
or uses another domain for its endpoints is [not supported](/Campfire/plugins/manifest/#sign-in-provider).

## Plugin pages

Review the page names and where they appear before approving `ui.pages`.
A **sidebar page** is available to all signed-in users, even when no servers
are selected. A **server tab** is available to anyone who can view that assigned
server. Use your own session: **View as** and API tokens cannot open pages.

Only opening a page runs its bundled browser code. Campfire identifies the
plugin above its isolated frame. Treat its contents as third-party software:
never enter panel credentials there. A page cannot extend Campfire's own forms.

Sidebar pages have no server context. A server tab can read approved information
about that server and ask you to run one of the plugin's manual actions.
Campfire shows a separate confirmation with the action, plugin and server.
The [same permissions and limits](#delegate-manual-actions) apply as in the
server menu. Cancelling the confirmation does not queue a run.

## Run an action

A plugin author chooses the events the plugin understands and declares any
named actions. Enabling a plugin grants its event subscriptions immediately,
but it never creates a schedule. An action can support any combination of:

- **Manual:** [run the action on a server](#delegate-manual-actions).
  Administrators can also run it from **Plugins** and check **Activity** for the result.
- **Scheduled:** use [Schedules](/Campfire/schedules/#plugin-actions) to choose a
  server, action and time. A suggested time is optional. Only an action that
  also supports manual runs offers **Run now** on its schedule.
- **Webhook:** an external service signs a request for one action and one
  assigned server. The service gets an acknowledgement, not the action result.

For a plugin that supports both manual and scheduled runs, see [Backup digest](/Campfire/plugins/examples/#backup-digest).

## Delegate manual actions

Server owners and administrators can already run manual actions. The built-in
Operator role cannot. To grant access, give a [server access role](/Campfire/authentication/#server-access-roles)
**Run plugin actions** (`server.plugins.run`) and assign it to a user or
platform role on the server.

This grants **all current and future manual actions** from enabled plugins
assigned to that server. There is no per-plugin or per-action selection.
Review the plugins before granting access: a run can use approved credentials,
send HTTP requests, write plugin storage or notify server viewers. The caller
does not get access to the plugin's settings or credentials.

Open **More server actions → Run plugin action**, choose the plugin and
action, review its description and select **Run now**. Queued does not mean
completed. Campfire rechecks access when the action runs. Power requests
also require `server.operate`, and backups require `server.backups.create`.
Without the corresponding permission Campfire denies the operation, even if
the plugin itself ran successfully.

Use your own browser session. API tokens and **View as** cannot run plugin
actions. Installation, configuration, approvals, plugin schedules, plugin
activity and retries remain administrator-only.

Each user, including an administrator, can start 10 direct runs per plugin
in a rolling minute, shared across servers and actions. Changing pages or
switching between the server and plugin menus does not reset this limit.

## Inbound webhooks

If any action supports webhooks, set a signing secret before enabling the
plugin. Generate a new random value, for example with `openssl rand -hex 32`.
Copy the output as text without the final newline into both the panel and the
sender's secret store. Campfire encrypts this secret and does not give it to
the plugin.

**Anyone with this key can invoke every webhook action on every server
assigned to this installation.** Review those actions and any server permissions
before sharing it. Replace the key in both places if exposed. Disable the
plugin to cancel queued work; rotating a key is not a way to recall a request.
Updating to a package with no webhook actions retires the signing key.

In **Overview**, select a server under **Webhook endpoints** and copy the
action's URL. Use the [signing example](/Campfire/api/administration/#plugin-webhooks)
to send a callback over HTTPS. A bot that needs to answer an interaction immediately
should acknowledge it itself and send a separate signed request to Campfire.
The plugin receives the JSON body, so exclude credentials and unnecessary
personal data. Check **Activity** for the result.

## What approval grants

| Permission           | Access                                                                         |
| -------------------- | ------------------------------------------------------------------------------ |
| `events.power`       | Power state changes and outcomes of power, installation, and update operations |
| `events.backups`     | Backup and restore outcomes, not archive contents                              |
| `events.game`        | Published game event text and fields, not uploaded media                       |
| `events.alerts`      | Console alert summaries and authored guidance, not raw log lines or evidence   |
| `servers.read`       | The selected server's ID, name, and last observed state                        |
| `servers.metrics`    | Fresh CPU, memory and disk measurements                                        |
| `servers.game_state` | Player count, capacity and **all** custom fields, including any player names   |
| `servers.settings`   | CPU, memory and disk limits, restart policy and the game integration switch    |
| `servers.power`      | Start, stop, restart or force stop the triggering server                       |
| `servers.backup`     | Request a full backup without stopping the triggering server                   |
| `notifications.send` | Send inbox messages to everyone with view access to the current server         |
| `storage`            | Private persistent key/value data for this installation                        |
| `auth.provider`      | Offer sign-in for explicitly linked accounts through the reviewed OIDC issuer  |
| `ui.pages`           | Run bundled browser code in isolated sidebar pages or server tabs              |
| `http`               | Up to five HTTPS requests (GET, POST or PUT) per run to approved hosts         |

All requested permissions are approved together. Event filters can narrow these
categories. The WebAssembly handler can read its declared settings, **including secrets**, and can
send data it receives to any approved host. Approval restricts hosts, not accounts,
paths, or recipients on those hosts. Requests can carry custom headers such as
`Authorization` and arbitrary body data. Use dedicated credentials and review the
publisher's code and data handling. A plugin can retain data it was previously
authorized to read. Reducing scope is not a way to erase that data.

Game state and game events are separate permissions. A plugin with `servers.game_state`
can read the latest snapshot on any run, even without listening for game events.
Check what your game publishes before approving this grant: custom fields can
include player names, invite codes and other private data. Game state is
unavailable when publishing is disabled or the snapshot has expired.

There is no access to arbitrary files, environment variables, shell commands,
Spark, the panel database, or other plugins. Page scripts do not run in the
panel document and cannot read plugin settings or secrets through the page API.
WebAssembly network requests exclude private addresses and redirects.

## Server actions

`servers.power` grants all four power controls: start, stop, restart and force
stop. **Force stop can lose unsaved data.** Even if a plugin normally only
starts the server, approve this permission only if you trust it to stop the
server too. Listening to `events.power` does not grant control.

`servers.backup` separately allows full backups without stopping the game.
Both permissions apply to **all triggers** for the plugin, not just one named
action. A run may request only one operation, on its own server.

Campfire considers the request only if the plugin finishes successfully.
Check plugin **Activity** for the decision:

- **Accepted:** Direct manual actions queue the operation under the caller's
  account. Events, webhooks and schedules (including **Run now**) queue it
  under the account of the administrator who approved the plugin.
  Follow the link to the operation in server **Activity**
  for the result. If the server or operation record is gone, the operation ID
  remains available for comparison with the audit log.
- **Cooldown:** A plugin operation on this server is queued, running or
  finished less than five minutes ago. All operations and plugins share this
  limit.
- **Denied:** Check the caller's server permissions, the approving
  administrator's access, the plugin's grants and the server assignment.

A successful plugin run does not mean the operation was accepted or completed.
If Spark disconnects before Campfire sends the operation, including during
the status check, the request waits for reconnection. Requests expire if
not dispatched within five minutes. Before dispatch, Campfire
rechecks the caller's permissions for direct actions, the approving
administrator's access, the server assignment and the plugin approval.
Changing another server's assignment does not cancel
the request. Disabling the plugin or removing and reassigning the target
server invalidates it. Campfire does not retry a dispatched operation.

## Inbox notifications

Approve `notifications.send` only if you trust the plugin to write messages
for **everyone who can view the server**. The plugin chooses the text, so
it could disclose secrets, player information or data from another assigned
server. Campfire chooses the recipients and adds the plugin ID and server name.
The plugin cannot choose an individual account or a different target server.

Each successful run can send one message. Campfire allows five messages per
plugin ID across all servers in a rolling minute. It suppresses identical
messages to the same server for five minutes, even if the server is renamed.
Plugin **Activity** shows whether Campfire created the notification, suppressed
a duplicate or reached the rate limit. Suppression does not fail or retry the
run. Created messages appear in **Notifications** and server **Activity**.
They qualify for [device push](/Campfire/notifications/#push-on-this-device)
but are not forwarded to Apprise, Discord or other plugins.

## Check for updates

In **Plugins**, choose **Check updates** to check every installed plugin with an
[update URL](/Campfire/plugins/manifest/#update-url). To check a single plugin,
open the plugin and choose **Actions → Check for updates** in the drawer header.
You can check and review a release while the current plugin is running.

**Check daily for updates** is off by default. In **Settings → Updates**, review
the publisher's URL, select **Check daily for updates** and choose **Save changes**
only if you trust the address. The panel downloads packages directly from the publisher,
which can see the panel's IP address. This is independent of the plugin's own
network permissions. Automatic checks continue even if the plugin is disabled.
To stop scheduled requests, clear the checkbox and choose **Save changes**.

With automatic checks enabled, Campfire looks for due checks at startup and
every ten minutes. A check is due if the **current package** has never been
checked or its last check was at least 24 hours ago, even if it failed.

A replacement or rollback starts unchecked. If the update URL is identical,
your consent carries over and Campfire can check again at the next sweep.
A different URL requires fresh consent.

You can check manually at any time. Checks never run the downloaded code,
change the installation or enable new permissions.

When a newer version is available, **Update available** appears in the
**Updates** column and beside the plugin name in every tab.
**Overview** shows the available version and when Campfire last checked.

1. Open the plugin and choose **Actions → Review update**. Compare versions, permissions,
   destinations and settings. **Settings changes** lists added, changed and
   removed fields, including newly required settings, without showing saved
   values. If the publisher changed the package after the check, review the
   new result before proceeding.
2. If the plugin is running, confirm **Disable plugin** before replacing it.
   Disabling cancels queued work and pauses schedules.
3. Choose **Update plugin** to install the package you reviewed. Check settings,
   approve the new permissions and enable it. Then
   [review paused schedules](#update-disable-or-remove).

A failed check does not mean the installed version is current. Verify the source
independently, especially if the publisher changed the contents of the installed
version without increasing its version number.

## Update, disable, or remove

Disable a plugin to stop new work and cancel pending work. An external request
already in flight may still arrive. Events missed while disabled are not
replayed. Disabling or suspending a plugin pauses its schedules. Re-enabling
the plugin never automatically resumes them.

To upload a newer version with the same ID, disable the plugin and choose
**Actions → Update from file**. This works even without an update URL. Compare
permissions and destinations, then recheck the settings and approve it before use.
Campfire retains one previous version. To restore it, disable the plugin and choose
**Actions → Roll back**. Both updates and rollbacks preserve private storage and
settings with matching keys and types, **except that changing or removing the
sign-in issuer discards the client ID and secret**. Neither operation restores
old settings or approval.
Review the list of settings that will be lost before confirming. If another
administrator changes the plugin while you are editing, copy any unsaved values
you need before reloading. Review the new configuration before approving it.
Back up data before changing versions; an older version might not understand data
written by a newer one.

After an update or rollback, enable the approved plugin and open
[Schedules](/Campfire/schedules/#plugin-actions). **Resume only the schedules
you still want to run.** Before resuming:

- If the schedule's saved package digest differs from the installed one, edit
  the schedule, reselect the action and save, even if the action ID is unchanged.
  If a rollback restores the matching package, no reselection is needed.
- If a one-time schedule's start time has passed, set a new future time.

Removal deletes all managed versions of that plugin ID, settings, credentials,
storage, plugin activity and schedule definitions.
It does not erase schedule execution history or administrator audit history,
or retract sent messages.
Revoke unused credentials with the provider as well.

## Execution and recovery

Plugin activity is separate from the server operation's outcome. A successful
run means the plugin completed, not that a recipient read a message. Campfire
makes up to three attempts for safe temporary failures, including the first.
An administrator's **Retry** resets this budget for the same run ID.
Each attempt starts the plugin from the beginning.

If a write may have gone through, repeating the run could duplicate it. Campfire
marks the run **Failed** and disables retry. This includes interrupted sends
and failures after a successful POST, PUT or plugin storage write.

After five consecutive terminal failures, Campfire suspends the plugin and
notifies administrators. Direct runs started by non-administrators appear in
activity but neither increase nor reset this failure count, even on retry.
Review the activity, fix the configuration or package, and explicitly enable
the plugin again. **Retry** is available only for eligible
failures that still match the enabled package and server scope.

The panel supports up to 32 installations. Each has one execution at a time,
32 MiB of WebAssembly memory, a five-second execution limit, and up to 10 MiB of
private storage. Each retains up to 1,024 activity entries, with at most 256
outstanding. At 192 outstanding runs, Campfire stops accepting direct runs
and their retries to leave the last 64 slots for events, schedules and webhooks.
Campfire prunes completed entries by last update. New events
are skipped when the backlog is full or an event exceeds 64 KiB. This is not an
archival feed.

Back up and restore the database together with two directories in the panel's
persistent state: `plugins/` (current and rollback modules and page archives) and
`plugin-secrets/` (encrypted credentials and their key). The database holds
manifests, checksums, settings, grants, work, and private plugin data.
Restoring an older backup can replay work completed after that backup.

Campfire manages `plugins/` on the existing state volume. Copying a file there
does not install a plugin. Campfire checks the file before enabling, running,
or rolling back a plugin. Startup and installation leave existing modules alone.
A successful update removes only the version displaced from the rollback slot.
An interrupted installation can leave unused files until you remove that plugin.
If a file is missing or changed, restore the matching file from backup before retrying.
