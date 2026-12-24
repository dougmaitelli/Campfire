---
title: Authentication and OIDC
description: Set up OpenID Connect, link accounts, and decide whether to keep local sign-in.
---

Campfire supports local passwords, one built-in OpenID Connect (OIDC) provider
and additional [plugin providers](#plugin-sign-in). You can use them together. For passwords, two-factor
authentication and browser sessions, see [My profile and security](/Campfire/authentication/profile/).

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

**Link existing accounts before signing in through OIDC.** Without a matching
[automatic link](#automatic-account-linking), signing in with a new OIDC identity
creates a separate ordinary account without the existing account's grants.
An identity already linked to one account cannot link to another.

1. Sign in **with your local administrator password**. From the account menu,
   choose **Link OIDC** and complete the provider's sign-in.
2. In a separate browser, sign in through OIDC. Check that you reach the
   **same administrator account** and can still open **Users**.
3. Before disabling local sign-in, have each existing user sign in locally and
   choose **Link OIDC**, or confirm that [automatic linking](#automatic-account-linking)
   is enabled and the provider will verify that user's eligible, admin-assigned
   email address.
4. To require OIDC, set `CAMPFIRE_DISABLE_LOCAL_LOGIN=true` and apply the
   configuration again. **This ends all local browser sessions and revokes
   their push subscriptions.**

### Remembered sign-in

To stay signed in, select **Stay signed in on this device** on the Campfire
sign-in page. Bookmarked sign-in links always start a standard session.
For a remembered session, Campfire asks the provider to reauthenticate you
(`max_age=0`) and checks the signed `auth_time`. If the
provider cannot confirm a recent sign-in, leave the option unchecked to use
standard OIDC sign-in. See [session limits](/Campfire/authentication/profile/#session-limits)
for expiry times and actions that require a recent sign-in.

### Account details

Creating an account on first OIDC sign-in requires the provider to supply a
valid email address. Later sign-ins update the name and email supplied by the
provider and preserve previous values when a claim is absent. New accounts use
the provider's preferred username, normalized to Campfire's username format. A unique suffix is added only when that username is already
in use. Existing OIDC accounts keep their usernames on subsequent sign-ins.

### Change the issuer URL

If the same provider moves to a new URL, update `CAMPFIRE_OIDC_ISSUER` and
restart the panel. Existing links and sessions continue to work. Campfire
validates tokens against the new issuer and matches accounts by the provider's
stable subject (`sub`), not by URL.

**Do not point the built-in OIDC configuration at a different identity service
or tenant** unless it preserves the same subject-to-person assignments. A reused
subject would grant access to the previous account, including administrator access.

If the provider is unavailable, see [Restore local sign-in](/Campfire/operations/administrator-recovery/#restore-local-sign-in).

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

## Plugin sign-in

Plugin providers are **link-only**. They cannot create accounts, match email
addresses, edit profiles or turn off local passwords. The automatic linking
and local sign-in settings above apply only to the built-in provider.

1. An administrator [configures and approves the provider](/Campfire/plugins/#sign-in-providers).
2. Sign in to your existing Campfire account. In the account menu, check the
   provider name and issuer before choosing **Link**. If asked, sign in again
   first. Complete the provider's sign-in in the same browser.
3. Test the new sign-in option in a separate browser. You should reach the same
   account with the same permissions. Keep an independent administrator login
   available for [recovery](/Campfire/operations/administrator-recovery/).

If the provider is unavailable, sign in with another method. **Stay signed in**
requires the same [recent sign-in proof](#remembered-sign-in) as built-in OIDC.
