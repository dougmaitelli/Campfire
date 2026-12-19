---
title: Reverse proxy
description: Serve Campfire over HTTPS, stream live console output, and keep Spark connections separate. Includes Caddy and nginx examples.
---

Use any HTTPS reverse proxy that can stream responses without buffering.
The proxy handles browser and API traffic. Sparks connect separately to
Campfire's own TLS listener.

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

Allow Spark hosts to reach the panel hostname on TCP `8443` directly.
Campfire generates and stores its own TLS certificates and authenticates
Sparks with client certificates. If a load balancer sits in front of this
listener, use **TCP passthrough** to `8443`. Do not terminate TLS at the
proxy or route Spark traffic through the browser port.

If Sparks use a different hostname or external port, set
`CAMPFIRE_AGENT_PUBLIC_URL` to the address they can reach, for example
`https://agents.example.com:8443`. With Compose, add it to the
[service environment](/Campfire/configuration/#optional-compose-settings).

## Example configurations

These examples assume the proxy runs directly on the panel host. Replace
`panel.example.com` with your hostname and `127.0.0.1:8080` with the panel's
HTTP address if you changed it.

### Caddy

Caddy streams server-sent events such as console output immediately by default.
For automatic HTTPS, point the hostname at the proxy and allow inbound TCP
`80` and `443`.

```text
panel.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

For a LAN-only hostname, you can add `tls internal` inside the site block
and install Caddy's root CA certificate on each client.

### nginx

Add this `server` block inside nginx's `http` context. The 8 MiB limit applies
to each request, not the whole file. Campfire uploads files and backups in chunks.

```nginx
server {
    listen 443 ssl;
    server_name panel.example.com;

    ssl_certificate     /etc/letsencrypt/live/panel.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/panel.example.com/privkey.pem;
    client_max_body_size 8m;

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
