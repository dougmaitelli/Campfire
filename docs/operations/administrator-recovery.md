---
title: Administrator recovery
description: Restore local access during an OIDC outage or reset a password or second factor on the panel host.
---

Use these commands on the **panel host**, not on a Spark. If you can still
sign in with a [recovery code](/Campfire/authentication/profile/#lost-your-authenticator),
try that before resetting 2FA. For Compose, use the same project and Compose
files as the running panel.

## Restore local sign-in

Set `CAMPFIRE_DISABLE_LOCAL_LOGIN=false`. If the provider is offline and
Campfire cannot start because OIDC discovery fails, changing that flag alone
won't help. Temporarily remove `CAMPFIRE_OIDC_ISSUER`, `CAMPFIRE_OIDC_CLIENT_ID`
and `CAMPFIRE_OIDC_CLIENT_SECRET`, and turn off `CAMPFIRE_OIDC_AUTO_LINK_EMAIL`.
Remove any corresponding CLI overrides too.

**Starting without OIDC revokes OIDC browser sessions and push subscriptions.**
Account links remain. [Apply the configuration](/Campfire/configuration/#applying-configuration)
and sign in locally. If necessary, [reset the administrator password](#administrator-password-recovery) now.
When the provider recovers, restore the OIDC settings and verify administrator
access through it before disabling password sign-in again.

## Administrator password recovery

Replace `NAME` with the administrator's username. Without `--username`, the
command selects the administrator with the lowest account ID, even if disabled.
**Resetting the password enables that account, signs out its browsers, removes
its push subscriptions and invalidates its personal API tokens.** It does not
remove [two-factor authentication](#two-factor-authentication-recovery).

Run the command in a terminal. It prints the password requirements and prompts
twice without displaying the password. For a binary installation, substitute
your configured database path or PostgreSQL URL:

```sh
sudo campfire reset-password --database /var/lib/campfire/panel.db --username NAME
```

For Docker:

```sh
docker compose exec campfire campfire reset-password --username NAME
```

For automation, save a new password meeting the configured policy (by default,
at least 15 characters, including uppercase, lowercase, a number, and a symbol)
in a private, mode-`0600` regular file and pass `--password-file`:

```sh
sudo campfire reset-password --username NAME \
  --database /var/lib/campfire/panel.db \
  --password-file /private/new-password
```

For Docker, place the file in the container's writable data directory, readable only by its UID `10001`, then run:

```sh
docker compose exec campfire campfire reset-password --username NAME \
  --password-file /var/lib/campfire/new-password
```

Remove temporary password files afterward. If password sign-in is disabled,
restore it before trying the new password.

## Two-factor authentication recovery

An administrator can remove another user’s local 2FA from **Users → Reset user’s
2FA**, using their authenticated administrator session. If the administrator is also locked out,
someone with access to the Campfire server can run:

```sh
sudo campfire reset-2fa --database /var/lib/campfire/panel.db --username NAME
```

For the Docker deployment, which inherits the configured database environment:

```sh
docker compose exec campfire campfire reset-2fa --username NAME
```

The command requires an explicit username. It removes that user’s authenticator
and recovery codes and signs out their browser sessions. It preserves the password
and API tokens. The user can sign in with their password; enrolling again is
optional. If necessary, reset the password separately. OIDC MFA is managed at the
identity provider and is unaffected by this command.

Back up the panel’s `auth-secrets` directory, including its encryption key,
alongside the database. It lives under the configured panel state directory
(`--data-dir`). The database stores secret references and hashed recovery codes,
not plaintext authenticator keys. Restore matching database and private-state
backups together.
