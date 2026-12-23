---
title: Accounts and access
---

Complete [first-run setup](/Campfire/getting-started/) to create
the initial administrator. Administrators create additional password accounts
from **Users**; there is no public password registration.

## Accounts and password recovery

Account creation requires an email address. An administrator can reset a local
user's forgotten password from **Users**. A locked-out administrator can use the
[host recovery command](/Campfire/operations/#administrator-password-recovery).
For public registration and self-service recovery, configure an OIDC provider
that offers those features and enable them there.

- **Lost your authenticator?** [Use a recovery code or reset local 2FA](#lost-your-authenticator).
- **Identity provider unavailable?** [Restore local sign-in](/Campfire/operations/#restore-local-sign-in).

## Install Campfire as an app

Open your panel over HTTPS and use your browser's install prompt or menu to
add Campfire to your home screen, dock, or app launcher. Installation options
vary by browser:

- **Chrome / Edge:** use the browser's install prompt, address-bar icon, or app menu.
- **iPhone / iPad:** in Safari, choose **Share → Add to Home Screen**. If shown,
  leave **Open as Web App** enabled.
- **Safari on supported macOS versions:** choose **File → Add to Dock**.

Campfire still requires a connection to the panel. Some platforms require
signing in separately inside the installed app. At sign-in you can choose
**Stay signed in on this device** on a personal phone or computer. The option
is off by default and works the same in a browser or installed app.

| Sign-in choice                | Sign in again after inactivity | Maximum time before signing in again |
| ----------------------------- | ------------------------------ | ------------------------------------ |
| Standard                      | 30 minutes                     | 12 hours                             |
| Stay signed in on this device | 7 days                         | 30 days                              |

Signing out or revoking a session ends panel access before either limit. Leave
the option off on a shared device. You do not need it to receive notifications.
For notifications while the app is closed, see
[Push on this device](/Campfire/notifications/#push-on-this-device).

## Roles and server membership

Built-in platform roles are **Admin**, **Server creator**, and **User**.
Administrators can define custom platform roles and server access roles on **Roles**.
Custom platform roles can grant `servers.create`; they cannot grant platform
administration. Server access roles grant permissions on assigned servers only.

### Creating servers and granting access

Administrators grant Spark provisioning access to individual users or platform
roles in the Spark's settings. This lets those users create servers on that Spark,
including users with the **User** platform role; they do not need to be assigned
**Server creator** first. Conversely, the **Server creator** role does not allow
creation on every Spark: non-administrators still need a grant for the chosen
Spark. Provisioning access does not grant Spark administration.

Server ownership and server memberships control access to individual servers.
Owners receive all server grants through the built-in **Owner** role, including
server deletion. Members receive the grants of their assigned server access role,
such as the built-in **Operator** role or a custom role. Only the actual owner and
panel administrators can change server access grants; a role or preset with broad
server permissions does not confer ownership.

### Give someone access to a server

1. Sign in as the server's owner or a panel administrator. The person receiving
   access must already have a Campfire account.
2. Open **More server actions → Edit server → Access**.
3. Under **Access grants**, choose **User**, the account, and its
   **Server access role**.
4. Choose **Add access**, review the grants, and save your changes.

To share with everyone assigned to a platform role, select **Platform role**
instead of **User**. This grants the selected server access role on this server;
it does not change anyone's platform role. To revoke a grant, remove it from
**Access** and save. Other grants or ownership can still provide access.

### Server access roles

Server access roles separate power controls, console access, files, backups, schedules,
configuration, installation, and deletion. Selecting a grant also selects its
prerequisites; removing a prerequisite immediately removes its dependent grants
without an additional confirmation. `server.view` is always selected for a
server access role. Parent permissions do not automatically select their children.

### Permission hierarchy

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

### Permission presets

Applying a preset replaces your current selection with the listed grants and
their prerequisites. You can then adjust individual grants.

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

### Permissions for related features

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

## View as another user

The built-in platform **Admin** role can open **View as…** from the account menu
and choose another enabled user. The panel then uses that user's current account
role, server memberships, ownership, and Spark provisioning grants for its normal
permission checks. Navigation, visible servers, files, backups, schedules, and
controls reflect the selected user's access.

This is an inspect-only preview. Changes are rejected by the API, including
server operations, file writes, schedule changes, and account changes. File reads,
downloads, and live console output remain available when the selected user's
permissions allow them. Personal API tokens are unavailable during preview.
Choose **Return to Admin** to end the preview.

Only authenticated Admin browser sessions can start a preview; server owners,
custom roles, and API tokens cannot. Preview does not create credentials or a
session for the selected user. Its cookie is bound to the Admin's current session,
persists across reloads, and applies to other tabs using that session. Open tabs
refresh when the preview starts or stops. Start, stop, and rejected changes are
audited under the real administrator's account.

From **My profile → Actions → My action history**, a signed-in user can review
the newest 50 retained audit records attributed to their account, including API
token actions. The list contains time, action, target identifier and outcome,
not request bodies, commands or credentials. The panel’s audit retention applies
(default 90 days; 0 disables age-based expiry). It is not a complete login or
server activity feed: unauthenticated and unattributed events are not included.
The history is unavailable to bearer tokens and during **View as**.

Permissions are rechecked on subsequent requests, including live console
reauthorization. Disabling or deleting the selected account blocks further preview
requests; refreshing the session ends the preview and explicitly returns to the
administrator's account. Signing out ends the administrator's session.

## OpenID Connect

For LAN deployments, [switch to HTTPS](/Campfire/reverse-proxy/#switch-from-lan-http-to-https)
before enabling OpenID Connect.

Complete local administrator setup first. Register your panel's public origin
followed by `/api/v1/auth/oidc/callback` as the callback URL at your provider.
For example, use `https://panel.example.com/api/v1/auth/oidc/callback`.

Set the [provider settings](/Campfire/configuration/#authentication) and
[restart or recreate the panel](/Campfire/configuration/#applying-configuration)
with local sign-in still enabled:

```dotenv
CAMPFIRE_OIDC_ISSUER=https://identity.example.com
CAMPFIRE_OIDC_CLIENT_ID=campfire
CAMPFIRE_OIDC_CLIENT_SECRET=replace-with-provider-secret
```

1. Sign in **with your local administrator password**. From the account menu,
   choose **Link OIDC** and complete the provider's sign-in.
2. In a separate browser, sign in through OIDC. Check that you reach the
   **same administrator account** and can still open **Users**.
3. Only then, if you want to require OIDC, set
   `CAMPFIRE_DISABLE_LOCAL_LOGIN=true` and apply the configuration again.

Don't start with an unlinked OIDC sign-in. Without a matching
[automatic link](#automatic-account-linking), this creates a separate ordinary
user account. An identity already linked to one account cannot link to another.

To stay signed in, select **Stay signed in on this device** on the Campfire
sign-in page. Bookmarked sign-in links always start a standard session.
For a remembered session, Campfire asks the provider to reauthenticate you
(`max_age=0`) and checks the signed `auth_time`. If the
provider cannot confirm a recent sign-in, leave the option unchecked to use
standard OIDC sign-in.

Creating an account on first OIDC sign-in requires the provider to supply a
valid email address. Later sign-ins update the name and email supplied by the
provider and preserve previous values when a claim is absent. New accounts use
the provider's preferred username, normalized to Campfire's username format. A unique suffix is added only when that username is already
in use. Existing OIDC accounts keep their usernames on subsequent sign-ins.

If the same provider moves to a new URL, update `CAMPFIRE_OIDC_ISSUER` and
restart the panel. Existing links and sessions continue to work. Campfire
validates tokens against the new issuer and matches accounts by the provider's
stable subject (`sub`), not by URL.

**Do not point the built-in OIDC configuration at a different identity service
or tenant** unless it preserves the same subject-to-person assignments. A reused
subject would grant access to the previous account, including administrator access.

### Automatic account linking

To grant access before a user signs in, enable `CAMPFIRE_OIDC_AUTO_LINK_EMAIL=true`
(or `--oidc-auto-link-email`). In **Users**, create the account with the email
your provider will verify. Leave the password blank for OIDC-only sign-in, then
assign the platform role and server grants. On first sign-in, Campfire links the
provider's subject to that account when the provider reports `email_verified: true`
for the assigned address. The user keeps the same ID and all assigned permissions.
If an account linked to the configured provider already lists the address,
Campfire reports the conflict in **Users**. Confirm the intended user's identity
with your provider before granting access to an existing account. If the
provider has the wrong address, correct it there and have the account holder
sign in again to refresh their Campfire profile.
A disabled account, an unverified claim for a reserved address, or an attempt
to claim an already-linked account is rejected.

Each admin-assigned address can be reserved for one account. Addresses entered
during setup, admin creation, or an admin email change are eligible. Editing your own email withdraws that eligibility. Matching preserves
the exact local-part and normalizes the domain. Older profiles of unknown origin
can use explicit linking from an authenticated session. With automatic linking
off, or without a matching assignment, a new identity gets an ordinary user
account. Later sign-ins use the linked subject even if the provider changes
the user's email. Each user can link one subject per provider.

## Profile SSH keys

For [SFTP key login](/Campfire/server-files/#sftp), open **My profile → Actions → SSH keys**. Add a named public key for each device (Ed25519, ECDSA, or RSA of at least 2048 bits; up to 32 per account). The list shows each key’s SHA-256 fingerprint. To rotate a key, add its replacement, test it, then revoke the old key. Revoking one does not affect the others. Campfire stores the fingerprint, not the key text or comment; the private key stays on your device. Key login uses the account’s server permissions, not a token’s scopes, expiry, or IP allowlist. It does not authenticate HTTP requests.

## Personal API tokens

In **My profile → Actions → API tokens**, create a named token and choose its
expiry and scopes. Copy the secret immediately; it cannot be retrieved later.
Send it as `Authorization: Bearer TOKEN` when calling the API.

For request examples, response formats, and the endpoint reference, see the
[panel API](/Campfire/api/).

A token can only use its account's current permissions. Scopes narrow that
access; they do not grant additional rights. Revoke tokens you no longer need.
Both local and OIDC users can create tokens.

Leave **Allowed IPs** blank to use the token from any address (the default for existing tokens). To restrict it, choose **Add IP or range** for each IPv4 or IPv6 address or CIDR range, for example `192.0.2.10` or `2001:db8:1234::/48`. You can add up to 64 entries. This applies to both the API and SFTP. To change the list, create a replacement token and revoke the old one.

Campfire checks the direct connection, not forwarded headers. Behind a reverse proxy or NAT, allowing its address allows every client connecting through it to use the token if they have the secret. Enforce end-client IP restrictions at the proxy in that deployment.
Server scopes use the same prerequisites as roles. Effective access is the
intersection of the account's current grants and the token's scopes; missing
prerequisites remove dependent grants from that intersection. SFTP checks file
grants on each operation. Scheduled executions retain the scopes of the token
that authorized them and recheck current account access before dispatch.
Changing server access grants requires an owner or administrator session, or
their full-access token.

### Platform token scopes

Platform token scopes are separate from the grants available to custom platform
roles. Selecting an administrative scope does not make an ordinary account an
administrator. Admin tokens can be narrowed to specific platform actions; custom
platform roles can grant only `servers.create`.

| Scope                  | Limits token access to                                                                                                      |
| ---------------------- | --------------------------------------------------------------------------------------------------------------------------- |
| `*`                    | All token-eligible account access; required for ownership-based access management and global Discord connection management. |
| `servers.create`       | Server creation and provisioning options, subject to Spark access                                                           |
| `servers.manage_all`   | Platform server management, including ownership reassignment and applying Ember definitions                                 |
| `sparks.manage`        | Spark administration; transfers also require `servers.manage_all`                                                           |
| `embers.manage`        | Ember definition management                                                                                                 |
| `users.manage`         | User administration                                                                                                         |
| `roles.manage`         | Role administration                                                                                                         |
| `audit.view`           | Platform audit history                                                                                                      |
| `notifications.read`   | Reading the account's notifications                                                                                         |
| `notifications.write`  | Marking the account's notifications as read                                                                                 |
| `notifications.manage` | Notification delivery status, testing, and retries                                                                          |

Server-specific endpoints still require their corresponding server scopes.
Platform scopes do not replace the server permission hierarchy or bypass token
scope checks.

## Active sessions

Use **My profile → Actions → Active sessions** to review signed-in browsers,
sign-in times, and recent activity. **This session** identifies the current browser.
Sign out any individual session, or choose **Sign out all other devices** to keep
only the current browser signed in. This also stops push notifications on other
devices, including those whose sessions have expired and no longer appear here.
Signing out the current session returns you to the login screen. Session management
is unavailable during **View as**.

Browser and device labels come from the browser’s user agent. Sessions created
before this feature may show unavailable device details or sign-in times. Last
activity is updated periodically, rather than on every request.

A remembered session older than 15 minutes requires another sign-in before
you can link an OIDC account, enroll or confirm an authenticator, reset another
user's MFA, create an API token, or add an SSH key. In **Users**, this also
applies to creating accounts or changing a password, email address, role, or
enabled status. Editing a display name alone does not require another sign-in.
Ordinary panel use does not restart the 15-minute window. Changing your own
password in **My profile** and removing MFA still require their usual proof.

## Language

In **My profile → Language**, choose a language or regional variant from the list, or select **Use browser language**. Save your profile to apply the choice across devices. When signed out or using the browser default, the panel uses your browser’s preferred language when available.

Campfire-generated inbox alerts use the recipient’s saved language (English if none is set). Changing your choice also changes how recent alerts are displayed. Older notifications, game output, and operator-written messages keep their original wording. Apprise uses the account language for personally addressed notifications and English for shared monitoring alerts.

## Appearance

In **My profile → Theme**, choose a built-in theme or one
[installed by the operator](/Campfire/configuration/#installed-panel-themes).
The change applies immediately across Campfire tabs, including the sign-in
screen and public status pages. The preference is saved in this browser,
not in your account.

## My profile and two-factor authentication

Open **My profile** from the account menu. Edit your display
name and email there for a local account, or at your identity provider for an
OIDC-linked account. Local-password users can also change their password by confirming
their current password. With 2FA enabled, you also need a fresh authenticator
code or an unused recovery code. New passwords must meet the
central password policy: by default, at least 15 characters including uppercase,
lowercase, a number, and a symbol. Existing passwords remain valid for sign-in.
Profile editing does not allow changing your username, role, or enabled state.

Sign in with your **local password** to manage local 2FA, even if you also
have a linked OIDC account. Under **Two-factor authentication**, choose
**Add authenticator** and name the
device. Scan the QR code or enter the setup key manually in your authenticator.
Your signed-in browser authorizes enrollment;
you do not need to enter your password again. Confirm a six-digit code within ten
minutes to activate the device. The first device also issues ten recovery codes,
shown once. Additional devices have independent secrets and retain those recovery
codes. QR codes are generated by the panel; no external service receives your secret.

Local sign-in asks for a second factor after checking your password. Each recovery
code works once with your password. Authenticator codes cannot be reused: wait
for a fresh code if you just used one to sign in or change a security setting.
You can enroll up to ten devices and remove them independently. Removal asks for a
fresh code from any enrolled authenticator or an unused recovery code. Removing the
last device turns off 2FA and clears the recovery codes. Adding or removing a device
signs out other browsers but preserves API tokens.

### Lost your authenticator?

If you still have a recovery code, choose **Lost your authenticator?** after entering
your username and password. An unused recovery code signs you in without removing
any devices or disabling MFA. Only that recovery code is consumed. Manage lost
devices from **My profile** after signing in.

Without a recovery code, ask an administrator to verify your identity and
open your account under **Users → Reset user’s 2FA**.
The authenticated administrator confirms the reset without re-entering a password
or MFA code. Administrators cannot use this action to reset themselves. API tokens and **View as** cannot
perform the reset. The action is audited.

A reset removes 2FA and recovery codes and signs out the affected browser
sessions. API tokens remain valid. You can sign in with your password and choose
whether to enroll again. For administrator lockouts, use the
[server-side recovery command](/Campfire/operations/#two-factor-authentication-recovery).
Password resets preserve 2FA; resetting one does not reset the other.

OIDC sign-ins continue to use the identity provider’s MFA policy. Campfire’s local
2FA settings and reset actions do not change MFA at the identity provider.
