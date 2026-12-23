---
title: Linux binary installation
---

On a Linux host with systemd and operating-system CA certificates, download
the amd64 or arm64 archive and its companion checksum file from
[GitHub Releases](https://github.com/dougmaitelli/Campfire/releases).
From the download directory, replace `VERSION` and `ARCH` below with the
downloaded values. **Stop if verification fails.** Download a matching archive
and checksum before trying again.

```sh
sha256sum -c campfire_VERSION_linux_ARCH.tar.gz.sha256 &&
  tar -xzf campfire_VERSION_linux_ARCH.tar.gz &&
  sudo install -m 0755 campfire /usr/local/bin/campfire
```

From the extracted archive, install the service and its environment file:

```sh
sudo useradd --system --home-dir /var/lib/campfire --shell /usr/sbin/nologin campfire
sudo install -d -m 0750 /etc/campfire
sudo install -m 0600 campfire.env.example /etc/campfire/campfire.env
sudo install -m 0644 deploy/systemd/campfire.service /etc/systemd/system/
```

Edit `/etc/campfire/campfire.env`. Choose one of the following setups.

**Trusted LAN only:** use the panel host's private IP in both settings. No DNS,
reverse proxy, or certificates of your own are needed.

```dotenv
CAMPFIRE_PUBLIC_URL=http://192.168.1.50:8080
CAMPFIRE_LISTEN=192.168.1.50:8080
```

HTTP sends credentials unencrypted. Restrict TCP `8080` to trusted devices and
never forward it from the internet.

**HTTPS:** for untrusted networks, internet access, OIDC, Web Push, or remote
MCP, set `CAMPFIRE_PUBLIC_URL=https://panel.example.com` with your hostname.
Keep `CAMPFIRE_LISTEN=127.0.0.1:8080` and forward requests there with an
[HTTPS reverse proxy](/Campfire/reverse-proxy/).

In either setup, allow Spark hosts to reach TCP `8443` directly or through TCP
passthrough. Campfire generates its own agent TLS certificates. Start the panel:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now campfire
sudo journalctl -u campfire -b
```

Open `CAMPFIRE_PUBLIC_URL` from another device on the LAN or, for HTTPS,
[check the proxy connection](/Campfire/reverse-proxy/#check-the-connection)
and open your panel URL.

Create the first administrator with the one-time setup token from the journal,
a username, an email address, and a password that meets the
[password requirements](/Campfire/authentication/profile/#password-requirements).
If you restart the panel before completing setup, use the new token from the
latest startup.

The service stores its data in `/var/lib/campfire`. Next,
[add a Spark](/Campfire/spark-agent/) to run game servers.
