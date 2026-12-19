---
title: Docker Compose setup
---

Just exploring? [Try it in 2 minutes](/Campfire/#try-it-in-2-minutes) with Docker
alone. Follow the steps below for a persistent panel that can run real games.

Use the included [`compose.yaml`](https://github.com/dougmaitelli/Campfire/blob/master/compose.yaml) and [`.env.example`](https://github.com/dougmaitelli/Campfire/blob/master/.env.example), either from a release archive or a checkout:

```sh
git clone https://github.com/dougmaitelli/Campfire.git
cd Campfire
cp .env.example .env
```

Edit `.env` and set your panel's public URL:

```dotenv
CAMPFIRE_PUBLIC_URL=https://panel.example.com
```

## Networking

Configure an [HTTPS reverse proxy](/Campfire/reverse-proxy/) to forward
browser and API traffic to `http://127.0.0.1:8080` without buffering console
output. If you changed `CAMPFIRE_HTTP_PORT`, use that port instead. Allow
Spark hosts to reach TCP `8443` directly or through TCP passthrough.

### LAN access

**Docker demo:** Run the [demo command](/Campfire/#try-it-in-2-minutes) on
the Docker host and open `http://<LAN-IP>:8080` from another device, for example
`http://192.168.1.50:8080`. Allow TCP `8080` from your trusted LAN only.
The demo uses HTTP and a public admin password.

**Docker Compose:** `http://<LAN-IP>:8080` will refuse connections by design.
Compose publishes the unencrypted browser port only on `127.0.0.1` so clients can't bypass HTTPS.
For a LAN installation, point your panel hostname at the host's LAN IP in local
DNS and open the **HTTPS hostname** with a certificate your devices trust.
See the [Caddy example](/Campfire/reverse-proxy/#caddy) for a LAN-only hostname.

## Bind mount permissions

The panel runs as UID `10001` and GID `10001` by default. If your bind mount
uses a different account, set `user` on the `campfire` service. With the supplied
Compose file, add this to `compose.override.yaml`:

```yaml
services:
  campfire:
    user: "1000:1000"
```

Replace `1000:1000` with the host account's numeric UID and GID (`id -u` and
`id -g` for the current user), then run `docker compose up -d`. The account
needs write access to the directory mounted at `/var/lib/campfire` and its
existing data. Setting `user` does not change host ownership or permissions.

## Start the panel

```sh
docker compose pull
docker compose up -d
docker compose logs campfire
```

[Check the proxy connection](/Campfire/reverse-proxy/#check-the-connection).

Open your configured HTTPS URL. On first startup, the logs contain a one-time administrator setup token. Enter it in the setup form with your username, email address, and a password of at least 15 characters. Restarting before setup completes generates a new token. Use the latest startup output.

The default setup uses SQLite and the container image's built-in settings. For
OIDC, S3 backups, SFTP, or other customizations, add
[optional Compose settings](/Campfire/configuration/#optional-compose-settings)
to the service's environment.

To supply your own agent certificate, set `CAMPFIRE_TLS_DIR` to a directory containing `panel.crt` and `panel.key`, both readable by the configured container user. Start Compose with `-f compose.yaml -f compose.agent-tls.yaml`. If you use `compose.override.yaml`, include `-f compose.override.yaml` as well. Preserve the certificate authority trusted by enrolled Sparks when changing TLS settings.

Continue with [adding a Spark](/Campfire/spark-agent/) and [creating your first server](/Campfire/first-server/).
