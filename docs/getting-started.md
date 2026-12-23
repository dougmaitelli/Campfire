---
title: Docker Compose setup
---

Just exploring? [Try it in 2 minutes](/Campfire/#try-it-in-2-minutes) with Docker
alone. Follow the steps below for a persistent panel that can run real games.

On a host with Docker and Docker Compose, get [`compose.yaml`](https://github.com/dougmaitelli/Campfire/blob/master/compose.yaml)
and [`.env.example`](https://github.com/dougmaitelli/Campfire/blob/master/.env.example)
from a [release archive](https://github.com/dougmaitelli/Campfire/releases)
or clone the repository:

```sh
git clone https://github.com/dougmaitelli/Campfire.git
cd Campfire
```

From the directory containing `compose.yaml`, run `cp .env.example .env`.

## Networking

Choose **one** of the following setups in `.env`. In both cases, allow Spark
game hosts to reach the panel on TCP `8443` directly or through TCP passthrough.
Campfire generates certificates for this separate TLS connection.

### LAN access

For a trusted LAN, replace `192.168.1.50` with the Docker host's stable private
IP in both lines. No DNS, reverse proxy, or certificates of your own are needed.

```dotenv
CAMPFIRE_PUBLIC_URL=http://192.168.1.50:8080
CAMPFIRE_HTTP_BIND=192.168.1.50
```

Changing the URL alone leaves the port bound to `127.0.0.1`. To use a different
host port, set `CAMPFIRE_HTTP_PORT` and change the port in the URL.

HTTP sends credentials unencrypted. Restrict the browser port to trusted
devices and never forward it from the internet.

### HTTPS access

Use HTTPS for untrusted networks, internet access, OpenID Connect, Web Push,
or remote MCP. Keep the default loopback bind and set your browser origin:

```dotenv
CAMPFIRE_PUBLIC_URL=https://panel.example.com
```

Configure an [HTTPS reverse proxy](/Campfire/reverse-proxy/) to forward
requests to `http://127.0.0.1:8080` without buffering console output.
You can also [switch from LAN access later](/Campfire/reverse-proxy/#switch-from-lan-http-to-https).

## Start the panel

```sh
docker compose pull
docker compose up -d
docker compose logs campfire
```

Open `CAMPFIRE_PUBLIC_URL` in your browser. For LAN access, try it from another
device on the network (for example, `http://192.168.1.50:8080`). For HTTPS,
[check the proxy connection](/Campfire/reverse-proxy/#check-the-connection).

Create the first administrator with the one-time setup token from the logs,
a username, an email address, and a password that meets the
[password requirements](/Campfire/authentication/profile/#password-requirements).
If you restart the panel before completing setup, use the new token from the
latest startup.

The panel stores its SQLite database and keys in the `campfire-data` volume.
Next, [add a Spark](/Campfire/spark-agent/) and
[create your first server](/Campfire/first-server/).

## Optional settings

For OIDC, S3 backups, SFTP, or other customizations, see
[optional Compose settings](/Campfire/configuration/#optional-compose-settings).

### Bind mount permissions

The default volume needs no user override. If you bind mount a host directory
at `/var/lib/campfire` and need a different account than the default
`10001:10001`, set `user` in `compose.override.yaml` beside `compose.yaml`:

```yaml
services:
  campfire:
    user: "1000:1000"
```

Replace `1000:1000` with the host account's numeric UID and GID (`id -u` and
`id -g` for the current user). Give it write access to the directory and its
existing data. Setting `user` does not change host ownership or permissions.
Run `docker compose up -d` to apply the override.

### Custom agent certificate

To replace the generated agent certificate, set `CAMPFIRE_TLS_DIR` in `.env`
to a host directory containing `panel.crt` and `panel.key`. Both files must
be readable by the configured container user. Preserve the certificate
authority trusted by enrolled Sparks.
If a new game host doesn't trust your private CA, provide its public certificate
during [Spark enrollment](/Campfire/spark-agent/#install-and-enroll).

```sh
docker compose -f compose.yaml -f compose.agent-tls.yaml up -d
```

When you specify files with `-f`, Compose does not load `compose.override.yaml`
automatically. If you also use that file, run this instead:

```sh
docker compose -f compose.yaml -f compose.override.yaml -f compose.agent-tls.yaml up -d
```

Use the same files in the same order for subsequent Compose commands.
