---
title: Settings reference
---

Panel settings support both an environment variable and a CLI flag.
Precedence is explicit CLI flag, then environment value, then built-in default.
For boolean flags, use `--flag=true` or `--flag=false` (a bare flag means `true`).
Deployment files may set values different from the binary defaults listed here. See the
[panel environment example](https://github.com/dougmaitelli/Campfire/blob/master/config/campfire.env.example)
for a configuration template.

## Core panel settings

| Setting               | CLI flag       | Purpose                                                         |
| --------------------- | -------------- | --------------------------------------------------------------- |
| `CAMPFIRE_PUBLIC_URL` | `--public-url` | Browser origin: HTTPS or trusted LAN HTTP by private IP         |
| `CAMPFIRE_LISTEN`     | `--listen`     | Browser and API listen address; binary default `127.0.0.1:8080` |
| `CAMPFIRE_DATABASE`   | `--database`   | SQLite file path or PostgreSQL connection URL                   |
| `CAMPFIRE_DATA`       | `--data-dir`   | Persistent panel identities, certificates, and SFTP host key    |

Use the exact origin users open, including any nonstandard port, without a path.
For [direct LAN access](/Campfire/getting-started/#lan-access), use an RFC 1918
IPv4 address or IPv6 unique local address, for example `http://192.168.1.50:8080`
or `http://[fd12:3456::50]:8080`. HTTP hostnames are not supported for LAN
access. HTTP does not protect credentials or sessions. Use
[HTTPS](/Campfire/reverse-proxy/) for untrusted networks, OIDC, Web Push, and
remote MCP.

The binary defaults to SQLite at `./data/panel.db`. To use PostgreSQL, create a
dedicated database and set `CAMPFIRE_DATABASE` to its connection URL. Unless you
set `CAMPFIRE_DATA`, the binary stores panel state beside the SQLite file or
in `./data` for PostgreSQL. Keep that directory persistent: the database does
not contain the panel's private signing authority. Run one active panel process
per installation.

## Installed panel themes

Campfire reads regular `*.json` files directly inside `$CAMPFIRE_DATA/themes` at panel startup. This directory is optional. With Docker Compose, place your files in a host directory (for example `./themes`) and add a read-only bind mount **alongside** the existing data volume:

```yaml
services:
  campfire:
    volumes:
      - campfire-data:/var/lib/campfire
      - ./themes:/var/lib/campfire/themes:ro
```

The panel process must be able to read the files. Recreate the container after adding the mount; restart it after editing the files, then reload the browser. No image rebuild is needed. Users choose the installed names under **My profile → Theme**. The picker saves the filename, including `.json`, in this browser, not in the account or under the display name. Renaming the display name keeps the selection; renaming or removing the file falls back to Campfire.

The catalog is public so themes also work before sign-in. Do not store secrets in manifests. Invalid files are skipped with a panel log warning. Files larger than 16 KiB, nested directories, and symbolic links are not loaded. Use a dedicated directory with at most 512 entries, including non-theme files and directories. A larger directory is skipped entirely with a warning. Within that budget, up to 128 themes are loaded in filename order.

To customize colors, fonts, and controls, see [Theme development](/Campfire/theme-development/) for the JSON format and examples.

## Spark connections

These settings configure the panel's listener for Spark agents, not browser access.

| Setting                     | CLI flag             | Purpose                                                                                                                     |
| --------------------------- | -------------------- | --------------------------------------------------------------------------------------------------------------------------- |
| `CAMPFIRE_AGENT_LISTEN`     | `--agent-listen`     | Dedicated Spark HTTPS listen address; defaults to `0.0.0.0:8443`; an empty value disables it                                |
| `CAMPFIRE_AGENT_PUBLIC_URL` | `--agent-public-url` | Spark connection URL when different from the default hostname and port                                                      |
| `CAMPFIRE_AGENT_TLS_CERT`   | `--agent-tls-cert`   | Custom server certificate path; provide together with the private key instead of using automatically generated certificates |
| `CAMPFIRE_AGENT_TLS_KEY`    | `--agent-tls-key`    | Private key for the custom Spark-listener certificate                                                                       |

By default, Sparks connect over **HTTPS** to the host from `CAMPFIRE_PUBLIC_URL`
on the port from `CAMPFIRE_AGENT_LISTEN` (default `8443`), even for HTTP panels.
Set `CAMPFIRE_AGENT_PUBLIC_URL` if Sparks use a different address or external
port. Keep this URL stable for enrolled Sparks.

If Campfire generates the agent TLS certificates, `campfire agent-ca` prints
the public CA certificate in PEM format. Run it on the panel host with the
panel's data directory, or use `docker compose exec -T campfire campfire agent-ca`
with Compose.

## Authentication

| Setting                         | CLI flag                 | Purpose                                                                                                                                                 |
| ------------------------------- | ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `CAMPFIRE_OIDC_ISSUER`          | `--oidc-issuer`          | Optional OpenID Connect provider issuer URL                                                                                                             |
| `CAMPFIRE_OIDC_CLIENT_ID`       | `--oidc-client-id`       | OpenID Connect client ID                                                                                                                                |
| `CAMPFIRE_OIDC_CLIENT_SECRET`   | `--oidc-client-secret`   | OpenID Connect client secret                                                                                                                            |
| `CAMPFIRE_OIDC_AUTO_LINK_EMAIL` | `--oidc-auto-link-email` | Link first-time OIDC logins by verified provider email to an admin-assigned address. Enables provisioning users without a password. Defaults to `false` |
| `CAMPFIRE_DISABLE_LOCAL_LOGIN`  | `--disable-local-login`  | Require OIDC after an administrator has been linked; defaults to `false`                                                                                |

See [Authentication and OIDC](/Campfire/authentication/oidc/) for provider setup and login safeguards.
For scripts that connect to this listener with a personal API token, see the
[panel API reference](/Campfire/api/).

## File access and uploads

| Setting                   | CLI flag           | Purpose                                                                               |
| ------------------------- | ------------------ | ------------------------------------------------------------------------------------- |
| `CAMPFIRE_MAX_UPLOAD_MIB` | `--max-upload-mib` | Per-file browser and SFTP upload limit; defaults to `1024` MiB; accepts `1–102400`    |
| `CAMPFIRE_SFTP_LISTEN`    | `--sftp-listen`    | Enable the optional SFTP listener; publish its TCP port separately                    |
| `CAMPFIRE_SFTP_HOST_KEY`  | `--sftp-host-key`  | Persistent SFTP SSH host-key path; defaults to `sftp_host_key` inside `CAMPFIRE_DATA` |

## Off-host backups

| Setting                  | CLI flag          | Purpose                                                                    |
| ------------------------ | ----------------- | -------------------------------------------------------------------------- |
| `CAMPFIRE_S3_BUCKET`     | `--s3-bucket`     | Optional S3 bucket for off-host backup storage                             |
| `CAMPFIRE_S3_REGION`     | `--s3-region`     | S3 region; defaults to `us-east-1`                                         |
| `CAMPFIRE_S3_PREFIX`     | `--s3-prefix`     | Optional object-key prefix for S3 backups                                  |
| `CAMPFIRE_S3_ENDPOINT`   | `--s3-endpoint`   | Custom endpoint for S3-compatible storage                                  |
| `CAMPFIRE_S3_PATH_STYLE` | `--s3-path-style` | Use path-style S3 addressing for compatible providers; defaults to `false` |

S3 credentials use the AWS SDK credential chain, including `AWS_ACCESS_KEY_ID`,
`AWS_SECRET_ACCESS_KEY`, and optional `AWS_SESSION_TOKEN`, shared configuration,
or an instance role. Credentials stay on the panel. Enable backup synchronization
and retention separately for each server; see [game backups](/Campfire/server-backups/).

## Monitoring and alerts

| Setting                              | CLI flag                      | Purpose                                                                                       |
| ------------------------------------ | ----------------------------- | --------------------------------------------------------------------------------------------- |
| `CAMPFIRE_RESOURCE_INTERVAL_SECONDS` | `--resource-interval-seconds` | Resource collection and alert evaluation interval; defaults to `10` seconds                   |
| `CAMPFIRE_RESOURCE_RETENTION_DAYS`   | `--resource-retention-days`   | Resource-history retention in days; defaults to `30`; accepts `1–365`                         |
| `CAMPFIRE_ALERT_CPU_PERCENT`         | `--alert-cpu-percent`         | CPU alert threshold relative to the server allocation; defaults to `90`, or `0` to disable    |
| `CAMPFIRE_ALERT_MEMORY_PERCENT`      | `--alert-memory-percent`      | Memory alert threshold relative to the server allocation; defaults to `90`, or `0` to disable |
| `CAMPFIRE_ALERT_DISK_PERCENT`        | `--alert-disk-percent`        | Disk alert threshold relative to the server allocation; defaults to `90`, or `0` to disable   |
| `CAMPFIRE_ALERT_DURATION_SECONDS`    | `--alert-duration-seconds`    | How long an alert or recovery condition must persist; defaults to `120` seconds               |
| `CAMPFIRE_ALERT_HEALTH_ENABLED`      | `--alert-health-enabled`      | Enable Spark connection and server health alerts; defaults to `true`                          |

### External notification delivery

In-app notifications and [installed-app push](/Campfire/notifications/#push-on-this-device)
work without Apprise. The following optional settings configure Apprise delivery;
URLs may contain credentials.

| Setting                 | CLI flag         | Purpose                                         |
| ----------------------- | ---------------- | ----------------------------------------------- |
| `CAMPFIRE_APPRISE_URL`  | `--apprise-url`  | Complete Apprise notification endpoint          |
| `CAMPFIRE_APPRISE_TAGS` | `--apprise-tags` | Comma-separated Apprise tags                    |
| `CAMPFIRE_APPRISE_URLS` | `--apprise-urls` | Comma-separated inline notification target URLs |

## Activity and game-event retention

| Setting                                | CLI flag                        | Purpose                                                                                 |
| -------------------------------------- | ------------------------------- | --------------------------------------------------------------------------------------- |
| `CAMPFIRE_AUDIT_RETENTION_DAYS`        | `--audit-retention-days`        | Audit-history retention in days; defaults to `90`; `0` keeps indefinitely               |
| `CAMPFIRE_OPERATION_RETENTION_DAYS`    | `--operation-retention-days`    | Completed operations and monitoring alerts in days; defaults to `90`; `0` keeps forever |
| `CAMPFIRE_NOTIFICATION_RETENTION_DAYS` | `--notification-retention-days` | Inbox and delivery history in days; defaults to `30`; `0` disables the age limit        |
| `CAMPFIRE_GAME_EVENT_RETENTION_DAYS`   | `--game-event-retention-days`   | Game-event retention in days; defaults to `30`; accepts `1–3650`                        |
| `CAMPFIRE_GAME_EVENT_LIMIT`            | `--game-event-limit`            | Maximum retained game events per server; defaults to `10000`; accepts `1–100000`        |

Records older than the configured retention period are eligible for automatic
deletion. Set each audit, operation or notification limit independently to
`0` to disable age-based cleanup, or `1–36500` for a specific age.
[Inbox cleanup](/Campfire/notifications/#inbox-retention) waits for pending deliveries.
[Discord history](/Campfire/discord/#delivery-history-retention) still has a per-destination count limit.

## Spark agent settings

These settings apply to the Spark process, not the panel. See
[adding a Spark](/Campfire/spark-agent/) for enrollment instructions and the
[Spark environment example](https://github.com/dougmaitelli/Campfire/blob/master/config/spark.env.example).

| Setting                  | CLI flag       | Purpose                                                                                                                               |
| ------------------------ | -------------- | ------------------------------------------------------------------------------------------------------------------------------------- |
| `SPARK_PANEL`            | `--panel`      | Panel's HTTPS agent URL for first enrollment                                                                                          |
| `SPARK_DATA`             | `--data`       | Persistent private agent-state directory; binary default is `spark-data`                                                              |
| `DOCKER_HOST`            | —              | Local Docker socket URL. Defaults to `unix:///var/run/docker.sock`. See [rootless setup](/Campfire/spark-agent/#use-rootless-docker). |
| `SPARK_CA_FILE`          | `--ca-file`    | Private CA certificate used to trust the panel's agent HTTPS listener                                                                 |
| `SPARK_TOKEN_FILE`       | `--token-file` | Private file containing a one-time enrollment token                                                                                   |
| `SPARK_ENROLLMENT_TOKEN` | —              | One-time enrollment token supplied through the environment; do not combine with `SPARK_TOKEN_FILE` or `--token-file`                  |

## Optional Compose settings

Compose reads these host port mappings from `.env`. They are not panel flags:

- `CAMPFIRE_HTTP_BIND` (default `127.0.0.1`) and `CAMPFIRE_HTTP_PORT` (default `8080`) publish the browser port. Prefer a specific LAN IP for direct access. `0.0.0.0` publishes on all IPv4 interfaces; never use it as the browser URL.
- `CAMPFIRE_AGENT_BIND` (default `0.0.0.0`) and `CAMPFIRE_AGENT_PORT` (default `8443`) publish the TLS listener. If you change the external port, set `CAMPFIRE_AGENT_PUBLIC_URL` too.

The base Compose file forwards `CAMPFIRE_PUBLIC_URL` and the optional
`CAMPFIRE_AGENT_PUBLIC_URL` from `.env` to the panel. Leave the latter empty
to derive the agent address from the browser origin. Before [switching to HTTPS](/Campfire/reverse-proxy/#switch-from-lan-http-to-https),
set it to the current agent URL so existing Sparks keep using the same IP.
Add other panel settings to the service's
`environment` section, either in `compose.yaml` or in a `compose.override.yaml`
beside it. Compose automatically merges that override when you run
`docker compose up -d` with default file discovery. If you specify files with
`-f`, include the override explicitly.

For example, this `compose.override.yaml` changes the upload limit:

```yaml
services:
  campfire:
    environment:
      CAMPFIRE_MAX_UPLOAD_MIB: "2048"
```

Adding a value to `.env` alone does not pass it into the container. Reference it
in the service's `environment` section when you want Compose to read it from
`.env`. Optional listeners such as SFTP also need a corresponding `ports` entry.

## Applying configuration

For Compose, update the service's environment settings or the `.env` values it
references. Run `docker compose up -d` from the deployment directory, keeping
**the same Compose files in their original order**. For example, if you deployed
with the base file and the custom Spark TLS override, use:

```sh
docker compose -f compose.yaml -f compose.agent-tls.yaml up -d
```

Include any other `-f` files in their original positions. Omitting an override
can remove settings or mounts, including the custom certificate and key.

For systemd, edit `/etc/campfire/campfire.env` and run `sudo systemctl restart campfire`.

Changing `CAMPFIRE_DATABASE` selects a different database; it does not migrate
existing records between SQLite and PostgreSQL. Use the
[backup guide](/Campfire/operations/backups/) to back up state before changes.
