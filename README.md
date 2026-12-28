<h1 align="center">
  <img src="web/public/brand/campfire.svg" alt="" width="144">
  <br>
  Campfire
</h1>

<p align="center">
  <a href="https://youtu.be/EOXTpOSfXlo">Watch the one-minute demo</a> ·
  <a href="#try-it-in-2-minutes">Try it in 2 minutes</a> ·
  <a href="#quick-start-with-docker-compose">Install with Docker Compose</a> ·
  <a href="https://github.com/dougmaitelli/campfire-embers/tree/main/embers">Official game catalog</a>
</p>

[![CI](https://github.com/dougmaitelli/Campfire/actions/workflows/ci.yml/badge.svg)](https://github.com/dougmaitelli/Campfire/actions/workflows/ci.yml)
[![GitHub release](https://img.shields.io/github/v/release/dougmaitelli/Campfire)](https://github.com/dougmaitelli/Campfire/releases)
[![GHCR](https://img.shields.io/badge/container-ghcr.io-blue)](https://github.com/dougmaitelli/Campfire/pkgs/container/campfire)

Campfire is a self-hosted game server management panel. Run games across Linux hosts, stream their consoles, edit their files, manage backups, and give friends access to the servers they use—all from one web interface.

## Try it in 2 minutes

Start a disposable panel with simulated game hosts on a trusted network. No domain, certificates, Spark installation, or game downloads required.

```sh
docker run --rm -p 8080:8080 ghcr.io/dougmaitelli/campfire:demo
```

Open [http://localhost:8080](http://localhost:8080) or `http://<Docker-host-LAN-IP>:8080` from another device. Sign in as `admin` with `Campfire-Dev-Password1!`. Open **Creative**, select **Start**, and watch the server go from **Stopped** to **Running** in the **Console** tab. Press **Ctrl+C** in the terminal to remove the container and discard your changes.

Docker publishes port `8080` on all interfaces. Anyone who can reach the demo can sign in as admin. Don't expose it to the internet, enter real credentials, or mount host files.

## How it works

| Name         | Role                                                                  |
| ------------ | --------------------------------------------------------------------- |
| **Campfire** | The panel for accounts, permissions, configuration, and schedules     |
| **Spark**    | An agent on a Linux game host that runs the Docker containers         |
| **Ember**    | A reusable definition for installing, configuring, and running a game |
| **Server**   | One game instance with its own settings, files, ports, and resources  |

One Spark can host several servers, and multiple servers can share an Ember.
The panel and a Spark can run on the same machine; Spark is still needed to run
the games. See [how Campfire works](https://dougmaitelli.github.io/Campfire/concepts/)
for an example.

## Documentation

- [Documentation website](https://dougmaitelli.github.io/Campfire/)
- [Panel API reference and integration guide](https://dougmaitelli.github.io/Campfire/api/)
- [Connect an MCP client](https://dougmaitelli.github.io/Campfire/mcp/)
- [Build a plugin and check its package offline](https://dougmaitelli.github.io/Campfire/plugin-development/)

## Features

### Game servers and hosts

- **[Multiple game hosts](https://dougmaitelli.github.io/Campfire/spark-agent/)** — enroll Sparks, track connectivity, update agents remotely, and clean up unused Docker resources
- **[Ember catalog and imports](https://dougmaitelli.github.io/Campfire/embers/)** — browse the official game catalog, create your own definitions, or import supported Pterodactyl and Pelican Eggs. Review changes before applying updates to servers
- **[Server configuration](https://dougmaitelli.github.io/Campfire/servers/#edit-a-server)** — allocate CPU, memory, disk space, and game ports. Stage changes while a server runs and see which ones require a restart
- **[Game server controls](https://dougmaitelli.github.io/Campfire/servers/)** — install, start, stop, restart, or reinstall games and configure automatic restart policies
- **[Game and runtime updates](https://dougmaitelli.github.io/Campfire/servers/#update-the-runtime-image)** — check for and apply Docker runtime image updates separately from [SteamCMD game updates](https://dougmaitelli.github.io/Campfire/servers/#update-game-files)
- **[Server copies and transfers](https://dougmaitelli.github.io/Campfire/server-transfers/)** — copy settings with or without game files, or move an existing server to another Spark and track progress

### Console, files, and backups

- **[Console and resource history](https://dougmaitelli.github.io/Campfire/servers/#console)** — stream game and installer output, reuse command snippets and recent commands, and follow CPU, memory, and uptime history
- **[Actionable console alerts](https://dougmaitelli.github.io/Campfire/servers/#respond-to-console-alerts)** — detect errors using Ember rules and open the relevant file or settings from **Needs attention**
- **[File management](https://dougmaitelli.github.io/Campfire/server-files/)** — search filenames and contents, edit text, transfer files, change permissions, verify checksums, and browse, create, or extract archives
- **[Optional SFTP gateway](https://dougmaitelli.github.io/Campfire/server-files/#sftp)** — access game files with a personal API token or SSH key using the same permissions as in the panel
- **[Backups and restoration](https://dougmaitelli.github.io/Campfire/server-backups/)** — back up a whole server or just its save data, pin snapshots, restore portable backups, and configure S3-compatible storage and per-server retention
- **[Scheduled actions](https://dougmaitelli.github.io/Campfire/schedules/)** — run actions once or on a recurring cron schedule in your chosen time zone, review execution history, and retry eligible failures

### Monitoring and integrations

- **[Server activity](https://dougmaitelli.github.io/Campfire/api/servers/#events-and-activity)** — follow operations, jobs, game events, and alerts. Inspect [crash records](https://dougmaitelli.github.io/Campfire/servers/#inspect-crash-records) for exit codes, recent console output, and evidence of out-of-memory kills
- **[Monitoring and notifications](https://dougmaitelli.github.io/Campfire/notifications/)** — receive resource and health alerts in your inbox, enable [push notifications](https://dougmaitelli.github.io/Campfire/notifications/#push-on-this-device) in the installed app, or forward alerts through Apprise
- **[Game integrations](https://dougmaitelli.github.io/Campfire/game-integrations/)** — display player counts, player lists, and custom game state, and retain events with screenshots and clips from game mods or adapters
- **[Discord integration](https://dougmaitelli.github.io/Campfire/discord/)** — send filtered event notifications and game media to multiple channels and publish live server cards with selected game fields
- **[Public status pages](https://dougmaitelli.github.io/Campfire/status-pages/#what-visitors-can-see)** — share availability, uptime history, connection addresses, and game integration data without requiring a panel account
- **[Panel plugins](https://dougmaitelli.github.io/Campfire/plugins/)** — run sandboxed WebAssembly plugins on events, schedules, signed webhooks, or manual requests. Delegate actions, add isolated pages and console tabs, and [review plugin updates](https://dougmaitelli.github.io/Campfire/plugins/#check-for-updates)
- **[Panel API](https://dougmaitelli.github.io/Campfire/api/) and [MCP](https://dougmaitelli.github.io/Campfire/mcp/#available-tools)** — build integrations or connect an MCP client directly to `/mcp` over Streamable HTTP. Start with read-only diagnostics and opt in to power controls or server, schedule, and backup creation

### Accounts and administration

- **[User accounts and roles](https://dougmaitelli.github.io/Campfire/authentication/#roles-and-server-membership)** — share servers with individual users or platform roles and choose who can create servers on each Spark
- **[Permission preview](https://dougmaitelli.github.io/Campfire/authentication/#view-as-another-user)** — administrators can use **View as…** to inspect another user's access without making changes
- **[Authentication](https://dougmaitelli.github.io/Campfire/authentication/profile/#my-profile-and-two-factor-authentication)** — sign in with a local password and optional two-factor authentication, [OpenID Connect](https://dougmaitelli.github.io/Campfire/authentication/oidc/), or an approved [plugin provider](https://dougmaitelli.github.io/Campfire/plugins/#sign-in-providers). Give integrations [scoped, expiring API tokens](https://dougmaitelli.github.io/Campfire/authentication/tokens/)
- **[Personal settings](https://dougmaitelli.github.io/Campfire/authentication/profile/)** — choose a language and theme, review active sessions, sign out other devices, and [install Campfire as an app](https://dougmaitelli.github.io/Campfire/authentication/profile/#install-campfire-as-an-app)
- **[Audit history](https://dougmaitelli.github.io/Campfire/operations/audit/)** — record administrative changes, authentication events, and operation outcomes with configurable retention
- **[SQLite or PostgreSQL](https://dougmaitelli.github.io/Campfire/configuration/#core-panel-settings)** — use the embedded SQLite database or connect to an existing PostgreSQL service
- **[Docker Compose](https://dougmaitelli.github.io/Campfire/getting-started/) or [Linux binary](https://dougmaitelli.github.io/Campfire/binary-installation/)** — run the panel in a container or install the standalone binary with the web UI included
- **[Panel update notices](https://dougmaitelli.github.io/Campfire/operations/#panel-update-notices)** — administrators can review release notes when a new stable version is available

## Screenshots

<table>
<tr>
<td width="50%">
<a href="screenshots/pages/dashboard.png"><img src="screenshots/pages/dashboard.png" alt="Campfire overview with resource allocations and server status"></a>
<p><em>Overview — resource usage, allocations, and server status across your Sparks.</em></p>
</td>
<td width="50%">
<a href="screenshots/pages/server-console.png"><img src="screenshots/pages/server-console.png" alt="Server console with live game logs and command input"></a>
<p><em>Console — live game output and command input alongside server details.</em></p>
</td>
</tr>
<tr>
<td width="50%">
<a href="screenshots/pages/schedules.png"><img src="screenshots/pages/schedules.png" alt="Recurring schedules and scheduled execution history"></a>
<p><em>Schedules — recurring server actions and their execution history.</em></p>
</td>
<td width="50%">
<a href="screenshots/pages/server-backups.png"><img src="screenshots/pages/server-backups.png" alt="Backups tab inside the server console"></a>
<p><em>Server backups — inspect snapshots and storage availability from the console's Backups tab.</em></p>
</td>
</tr>
</table>

## Quick start with Docker Compose

You need Docker Engine with Compose for the panel, and a Linux game host with
local Docker Engine (rootful or rootless) and the Docker CLI for Spark. See
[game host requirements](https://dougmaitelli.github.io/Campfire/spark-agent/)
for details.

Use the included [compose.yaml](compose.yaml) and [.env.example](.env.example):

```sh
git clone https://github.com/dougmaitelli/Campfire.git
cd Campfire
cp .env.example .env
```

For a **trusted LAN**, put the Docker host's private IP in both settings in
`.env`. No proxy, DNS, or certificates of your own are needed.

```dotenv
CAMPFIRE_PUBLIC_URL=http://192.168.1.50:8080
CAMPFIRE_HTTP_BIND=192.168.1.50
```

Restrict TCP `8080` to the trusted LAN. HTTP exposes passwords, session cookies,
and tokens to anyone who can intercept traffic. For internet access, untrusted
networks, OIDC, Web Push, or remote MCP, keep the default `127.0.0.1` bind,
set `CAMPFIRE_PUBLIC_URL=https://panel.example.com` with your hostname, and use
an [HTTPS reverse proxy](https://dougmaitelli.github.io/Campfire/reverse-proxy/).

In either setup, allow Spark hosts to reach TCP `8443` for TLS connections.
When [switching a LAN panel to HTTPS](https://dougmaitelli.github.io/Campfire/reverse-proxy/#switch-from-lan-http-to-https),
preserve the agent URL that enrolled Sparks already use.

```sh
docker compose pull
docker compose up -d
docker compose logs campfire
```

Open `CAMPFIRE_PUBLIC_URL` and create the first administrator using the one-time
setup token in the startup logs. [Install a Spark](https://dougmaitelli.github.io/Campfire/spark-agent/#install-and-enroll)
on the game host.
On **Embers**, choose **Browse official catalog** from the page actions to review
and import a game definition. Use it to create, install, and start your first server.

See [Docker setup](https://dougmaitelli.github.io/Campfire/getting-started/), [binary installation](https://dougmaitelli.github.io/Campfire/binary-installation/), and [your first server](https://dougmaitelli.github.io/Campfire/first-server/) for the full steps.

## Configuration and recovery

The example Compose file uses SQLite and the container image's defaults. Only
the public URL is required in `.env`. Add settings for OIDC, S3 storage,
SFTP, or Apprise through the Compose service's environment; see the
[configuration guide](https://dougmaitelli.github.io/Campfire/configuration/#optional-compose-settings)
and [full environment reference](config/campfire.env.example). Values added to
`.env` are passed to the container only when referenced by the service.

Keep the `campfire-data` volume persistent: it holds private identities and the
default SQLite database. Back up the panel volume, your database, and each
Spark's state and game data before upgrades. Game snapshots protect individual
games; they do not replace an [installation backup](https://dougmaitelli.github.io/Campfire/operations/backups/).
See [Upgrading Campfire](https://dougmaitelli.github.io/Campfire/operations/)
or [Administrator recovery](https://dougmaitelli.github.io/Campfire/operations/administrator-recovery/).

## Development

On macOS or Linux, install the
[development prerequisites](https://dougmaitelli.github.io/Campfire/development/)
and start the app with simulated game hosts:

```sh
make dependencies
make dev-mock
```

Open `http://localhost:8081` and sign in with `admin` / `Campfire-Dev-Password1!`.
Mock mode runs the panel and Spark file operations on isolated local directories
under `data/mock`, with synthetic game containers. You can extract archives,
restore backups, and transfer servers without Docker or elevated privileges.
Each `make dev-mock` launch replaces the database and files in `data/mock` with
fresh examples. Automatic rebuilds keep your changes. See the
[development guide](https://dougmaitelli.github.io/Campfire/development/) for tests
and local documentation commands.

## Support

Use [GitHub issues](https://github.com/dougmaitelli/Campfire/issues) for reproducible bugs and feature requests. Include the Campfire and Spark versions, relevant deployment details, and logs with credentials and enrollment tokens removed.
