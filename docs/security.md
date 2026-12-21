---
title: Security and storage
---

Campfire can control game processes and modify game data. Protect browser access with HTTPS and grant users only the permissions they need. Treat imported game images and installation scripts as executable code to review before running.

Use [direct HTTP](/Campfire/getting-started/#lan-access) only on a trusted LAN.
Anyone on the network path can read credentials, cookies, and enrollment tokens
or modify the panel's responses. Spark connections use TLS independently of
the browser connection.

The supplied panel container runs as UID/GID `10001`, with a read-only root filesystem, dropped capabilities, and no Docker socket. Spark runs with the privileges needed to manage Docker and game file ownership. Keep its state on the Docker execution host, and protect both panel and Spark identity files.

Review [panel plugins](/Campfire/plugins/#what-approval-grants) before enabling
them. A plugin can send its own secrets and selected server data to approved
hosts. [Delegating manual actions](/Campfire/plugins/#delegate-manual-actions)
lets users trigger those requests with the plugin's credentials, including
actions added later. Anyone with a [webhook signing key](/Campfire/plugins/#inbound-webhooks)
can trigger the installation's webhook actions, including any that request
power operations (including force stop) or backups if approved. Use dedicated credentials and protect the
database and panel state together.

Approving [`ui.pages`](/Campfire/plugins/#plugin-pages) lets the publisher run
browser code inside sandboxed frames. Sidebar pages reach every signed-in user;
tabs reach viewers of assigned servers. Campfire blocks direct API and network
fetches, isolates the page from panel storage and requires native confirmation
for manual actions. Isolation does not make untrusted code safe: pages can
imitate sign-in prompts, collect information entered into the frame, consume
browser resources or misrepresent what an action does. Never enter credentials
there. Approve only code and publishers you trust.

For filesystem requirements, hard game-data limits, and host capacity planning,
see [Spark disk quotas and host storage](/Campfire/spark-agent/#disk-quotas-and-host-storage).
