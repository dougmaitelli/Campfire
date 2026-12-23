---
title: Reverse proxy
description: Serve Campfire over HTTPS, stream live console output, and keep Spark connections separate. Includes Caddy and nginx examples.
---

Use any HTTPS reverse proxy that can stream responses without buffering.
The proxy handles browser and API traffic. Sparks connect separately to
Campfire's own TLS listener.
On a [trusted LAN](/Campfire/getting-started/#lan-access), a proxy is optional.
Use HTTPS for internet access, untrusted networks, OIDC, Web Push, and remote MCP.

## Browser and API traffic

Set `CAMPFIRE_PUBLIC_URL` to the HTTPS origin users open in their browsers,
for example `https://panel.example.com`. Terminate HTTPS at the proxy on
TCP `443` and forward requests to the panel over HTTP.

- **Proxy on the panel host:** use `http://127.0.0.1:8080` with the default
  [Docker Compose](/Campfire/getting-started/) or [Linux binary](/Campfire/binary-installation/) setup.
- **Proxy in a separate container:** if the proxy shares a Docker network
  with the `campfire` service, use `http://campfire:8080`. The container's
  `localhost` points to the proxy, not the panel.

Preserve the request path and `Host` header. Stream
[live console events](/Campfire/api/guide/#follow-live-console-output)
without buffering. For [MCP clients](/Campfire/mcp/), forward `POST /mcp`
unchanged, including `Authorization` and `Campfire-MCP-Capabilities`.

## Spark connections

By default, allow Spark hosts to reach the panel hostname on TCP `8443` directly.
The Spark installer and packages also use this port, not the browser proxy.
Campfire generates and stores its own TLS certificates and authenticates
Sparks with client certificates. If a load balancer sits in front of this
listener, use **TCP passthrough** to `8443`. Do not terminate TLS at the
proxy or route Spark traffic through the browser port.

If Sparks use a different hostname or external port, set
`CAMPFIRE_AGENT_PUBLIC_URL` to the address they can reach, for example
`https://agents.example.com:8443`.

## Switch from LAN HTTP to HTTPS

Keep your existing database and `campfire-data` volume or binary data directory.
There is no need to reinstall the panel or re-enroll Sparks.

1. Before changing the browser URL, keep the agent URL that existing Sparks
   use. If it was derived from the old LAN IP, set
   `CAMPFIRE_AGENT_PUBLIC_URL=https://192.168.1.50:8443` with that IP in
   `.env` (Compose) or `/etc/campfire/campfire.env` (binary).
   Keep that address reachable and preserve the agent CA.
2. Point your hostname at the proxy and [configure HTTPS](#example-configurations)
   with a valid certificate. Forward requests to the panel's current HTTP address.
   [Check only `/healthz` over HTTPS](#check-the-connection) for now. Browser
   sign-in still expects the LAN HTTP origin until you restart Campfire.
3. Set `CAMPFIRE_PUBLIC_URL=https://panel.example.com` with your hostname.
4. Remove `CAMPFIRE_HTTP_BIND` from `.env` to restore the loopback default,
   or set `CAMPFIRE_LISTEN=127.0.0.1:8080` for the binary. Prepare the proxy's
   [new upstream address](#browser-and-api-traffic) without reloading it yet.
5. With Compose, run `docker compose up -d` with the same Compose files you
   used for the original deployment. For example, if you supply your own
   agent certificate, run `docker compose -f compose.yaml -f compose.agent-tls.yaml up -d`.
   Include any other overrides in their original order. For the binary,
   run `sudo systemctl restart campfire`.
6. As soon as the panel restarts, reload the proxy with the new upstream.
   Remove any other external publishing or forwarding of port `8080`.
7. [Check HTTPS again](#check-the-connection) and sign in at the HTTPS URL.
   Confirm another LAN device can no longer open the old HTTP URL and check
   that Sparks reconnect.

## Example configurations

These examples assume the proxy runs directly on the panel host. Replace
`panel.example.com` with your hostname and `127.0.0.1:8080` with the panel's
HTTP address if you changed it.

### Caddy

Caddy streams server-sent events such as console output immediately by default.

```text
panel.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

### nginx

Add this `server` block inside nginx's `http` context. The limit applies to each
request. Campfire uploads server files and backups in chunks, but sends each
[plugin package](/Campfire/plugins/) as a single ZIP request of up to 16 MiB.

```nginx
server {
    listen 443 ssl;
    server_name panel.example.com;

    ssl_certificate     /etc/letsencrypt/live/panel.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/panel.example.com/privkey.pem;
    client_max_body_size 16m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_read_timeout 1h;
    }
}
```

## Check the connection

Once Campfire is running, check the proxy using your panel hostname:

```sh
curl -i https://panel.example.com/healthz
```

Expect `204 No Content`. A `502` usually means the proxy can't reach the
panel. If console lines arrive in batches, check buffering at every proxy
between the browser and Campfire.
