---
title: API tokens and SSH keys
description: Create scoped personal tokens, restrict their use by IP address, and manage SFTP keys.
---

Use a personal token for the [panel API](/Campfire/api/) or an [MCP client](/Campfire/mcp/).
For [SFTP](/Campfire/server-files/#sftp), use a token or a device-specific
[SSH key](#profile-ssh-keys). Adding either credential can require a
[recent sign-in](/Campfire/authentication/oidc/#active-sessions).

## Personal API tokens

In **My profile → Actions → API tokens**, create a named token and choose its
expiry and scopes. Copy the secret immediately; it cannot be retrieved later.
Send it as `Authorization: Bearer TOKEN` when calling the API.

A token can only use its account's current permissions. Scopes narrow that
access; they do not grant additional rights. Revoke tokens you no longer need.
Both local and OIDC users can create tokens.

Leave **Allowed IPs** blank to use the token from any address (the default for existing tokens). To restrict it, choose **Add IP or range** for each IPv4 or IPv6 address or CIDR range, for example `192.0.2.10` or `2001:db8:1234::/48`. You can add up to 64 entries. This applies to both the API and SFTP. To change the list, create a replacement token and revoke the old one.

Campfire checks the direct connection, not forwarded headers. Behind a reverse proxy or NAT, allowing its address allows every client connecting through it to use the token if they have the secret. Enforce end-client IP restrictions at the proxy in that deployment.

### Server token scopes

Server scopes use the same [prerequisites as roles](/Campfire/authentication/permissions/). Effective access is the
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

## Profile SSH keys

1. Open **My profile → Actions → SSH keys**.
2. Add a named public key for each device. Campfire accepts Ed25519, ECDSA and RSA (at least 2,048 bits), up to 32 keys per account.
3. Check the SHA-256 fingerprint in the list. To rotate a key, add its replacement, test it, then revoke the old key.

Revoking one does not affect the others. Campfire stores the fingerprint, not the key text or comment; the private key stays on your device. Key login uses the account’s server permissions, not a token’s scopes, expiry, or IP allowlist. It does not authenticate HTTP requests.
