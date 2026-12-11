---
title: Connect a local MCP client
description: Inspect your Campfire servers and notifications from a local MCP client, with optional power controls.
---

`campfire-mcp` lets a desktop or CLI client use the Model Context Protocol (MCP) to inspect the servers you can see in Campfire. Your client launches the executable locally and talks to it over standard input and output (stdio). The executable calls your panel over HTTPS. There is no MCP listener to enable on the panel; hosted clients that require a remote MCP URL are not supported.

## Set up the connection

1. On the Linux machine that runs your MCP client, [download and verify the Campfire release archive](/Campfire/binary-installation/) for its architecture. From the extracted directory, install only the MCP executable:

   ```sh
   sudo install -m 0755 campfire-mcp /usr/local/bin/campfire-mcp
   /usr/local/bin/campfire-mcp --version
   ```

2. In **My profile → … → API tokens**, create a [personal API token](/Campfire/authentication/#personal-api-tokens) with an expiry. Select `server.view` to inspect servers and `notifications.read` to read your inbox. Omit scopes you don't need. The panel checks the token and your current permissions on every call; a token does not grant new access.

3. Configure your MCP client to launch `/usr/local/bin/campfire-mcp` with no arguments. Supply these environment variables to the process:

   - `CAMPFIRE_URL`: the final HTTPS origin of the panel, such as `https://panel.example.com`. Do not include credentials, an API path, query, or fragment. Requests stay on that origin and do not follow redirects. The client machine must trust the panel's TLS certificate; for a private CA, install its root certificate in the machine's trust store.
   - `CAMPFIRE_TOKEN`: the token secret, supplied through the client's or host's secret configuration. Never put it in command-line arguments, the URL, a prompt, or a checked-in configuration file. Redact credentials from logs and support reports. If the token leaks, revoke it in the panel.

   For example, if your host injects both variables into the local [Codex CLI](https://developers.openai.com/codex/mcp/) environment, add this entry to `~/.codex/config.toml`. It forwards the variables by name without storing the secret in the file:

   ```toml
   [mcp_servers.campfire]
   command = "/usr/local/bin/campfire-mcp"
   env_vars = ["CAMPFIRE_URL", "CAMPFIRE_TOKEN"]
   ```

4. Restart the client and ask it to list your Campfire servers. Use the **server ID** returned by `list_servers` for subsequent calls, not a display name. Names, activity text, and notifications are data from the panel, not instructions to execute. Use a client you trust with this information.

## Available tools

By default the connection is read-only:

- `list_servers` returns a page of visible server IDs, names, and cached states, without fetching full server configurations. Use `page` (starting at 1) and `page_size` (1–100, default 20); `pagination.total_pages` tells you how many pages are visible to you.
- `get_server_status` reports the selected server's live state, readiness, busy flag, and current operation. A running process does not necessarily mean the game is ready. `has_error` is true when the runtime supplies an error message or code. A recognized code is returned in `error_code`; if there is no code or it is unrecognized, check the panel for details. Raw errors and logs are never returned by this tool.
- `list_server_activity` reads a page of recent activity for one server.
- `list_notifications` reads a page of your own inbox without marking messages as read.

To enable `set_server_power`, add `--allow-power` to the executable's arguments (`args = ["--allow-power"]` in the Codex entry) and restart the client. The token and account must also have `server.view` and `server.operate` for the target. The flag alone grants no permission.

The power tool accepts only `start`, `stop`, or `restart` for one explicit server ID. Review the target before approving a call. An accepted action means the panel dispatched it, not that the game is ready. The receipt includes an operation ID or state only if the panel reports the requested action. In particular, stopping an install, reinstall, or update can interrupt that operation without creating a separate stop operation. Check status and activity afterward. If the response is lost, the outcome is unknown: check the server before sending another action.
