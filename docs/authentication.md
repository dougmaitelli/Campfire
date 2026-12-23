---
title: Users and roles
description: Create accounts, share game servers, assign roles, and preview access as another user.
---

Complete [first-run setup](/Campfire/getting-started/) to create
the initial administrator. Administrators create additional password accounts
from **Users**; there is no public password registration.

For sign-in settings, see [Authentication and OIDC](/Campfire/authentication/oidc/).
To manage your own account, see [My profile and security](/Campfire/authentication/profile/)
or [API tokens and SSH keys](/Campfire/authentication/tokens/).

## Accounts and password recovery

Account creation requires an email address. An administrator can reset a local
user's forgotten password from **Users**. A locked-out administrator can use the
[host recovery command](/Campfire/operations/administrator-recovery/#administrator-password-recovery).
For public registration and self-service recovery, configure an OIDC provider
that offers those features and enable them there.

- **Lost your authenticator?** [Use a recovery code or reset local 2FA](/Campfire/authentication/profile/#lost-your-authenticator).
- **Identity provider unavailable?** [Restore local sign-in](/Campfire/operations/administrator-recovery/#restore-local-sign-in).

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

On a new installation, **Operator** is the only assignable server role. It
includes file deletion and backup restoration. For narrower access, ask an
administrator to create a server role in **Roles** using a
[preset](/Campfire/authentication/permissions/#permission-presets) such as **Log viewer**
before you share the server.

1. Sign in as the server's owner or a panel administrator. The person receiving
   access must already have a Campfire account.
2. Open **More server actions → Edit server → Access**.
3. Under **Access grants**, choose **User** and the account. If there are
   multiple roles, choose a **Server access role**. Otherwise the only role
   applies automatically.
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

Check the [permissions reference](/Campfire/authentication/permissions/) to
compare presets or find the prerequisites for a specific action.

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

Permissions are rechecked on subsequent requests, including live console
reauthorization. Disabling or deleting the selected account blocks further preview
requests; refreshing the session ends the preview and explicitly returns to the
administrator's account. Signing out ends the administrator's session.
