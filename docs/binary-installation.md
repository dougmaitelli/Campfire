---
title: Linux binary installation
---

Download the Linux amd64 or arm64 archive and its companion checksum file from
[GitHub Releases](https://github.com/dougmaitelli/Campfire/releases).
From the download directory, replace `VERSION` and `ARCH` below with the
downloaded values:

```sh
sha256sum -c campfire_VERSION_linux_ARCH.tar.gz.sha256
tar -xzf campfire_VERSION_linux_ARCH.tar.gz
sudo install -m 0755 campfire /usr/local/bin/campfire
```

The panel host needs operating-system CA certificates. Game hosts need a local Docker Engine and the Docker CLI. For a rootless daemon, configure its socket before running the panel's enrollment helper. See [Spark setup](/Campfire/spark-agent/#use-rootless-docker).

For a systemd panel installation, run these commands from the extracted archive:

```sh
sudo useradd --system --home-dir /var/lib/campfire --shell /usr/sbin/nologin campfire
sudo install -d -m 0750 /etc/campfire
sudo install -m 0600 campfire.env.example /etc/campfire/campfire.env
sudo install -m 0644 deploy/systemd/campfire.service /etc/systemd/system/
```

Edit `/etc/campfire/campfire.env` to set `CAMPFIRE_PUBLIC_URL` to your HTTPS origin.
Configure an [HTTPS reverse proxy](/Campfire/reverse-proxy/) to forward
requests to `http://127.0.0.1:8080` without buffering console output.
Allow Spark hosts to reach TCP `8443` directly or through TCP passthrough.
Then start the panel:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now campfire
sudo journalctl -u campfire -b
```

[Check the proxy connection](/Campfire/reverse-proxy/#check-the-connection),
then use the setup token from the journal to create the first administrator.
The service persists state in `/var/lib/campfire`. Continue with
[adding a Spark](/Campfire/spark-agent/).
