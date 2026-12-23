---
title: Authentication and OIDC
description: Set up OpenID Connect, link accounts, and manage browser sessions.
---

Campfire supports local passwords and one optional OpenID Connect (OIDC)
provider. You can keep both sign-in methods. For local password changes and
two-factor authentication, see [My profile and security](/Campfire/authentication/profile/).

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

### Remembered sign-in

To stay signed in, select **Stay signed in on this device** on the Campfire
sign-in page. Bookmarked sign-in links always start a standard session.
For a remembered session, Campfire asks the provider to reauthenticate you
(`max_age=0`) and checks the signed `auth_time`. If the
provider cannot confirm a recent sign-in, leave the option unchecked to use
standard OIDC sign-in.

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

## Install Campfire as an app

Open your panel over HTTPS and use your browser's install prompt or menu to
add Campfire to your home screen, dock, or app launcher. Installation options
vary by browser:

- **Chrome / Edge:** use the browser's install prompt, address-bar icon, or app menu.
- **iPhone / iPad:** in Safari, choose **Share → Add to Home Screen**. If shown,
  leave **Open as Web App** enabled.
- **Safari on supported macOS versions:** choose **File → Add to Dock**.

Campfire still requires a connection to the panel. Some platforms require
signing in separately inside the installed app.

## Session limits

At sign-in you can choose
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
