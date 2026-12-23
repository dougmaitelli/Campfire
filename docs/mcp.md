---
title: Connect an MCP client
description: Connect to Campfire over Streamable HTTP to diagnose server issues and opt in to power controls or server, schedule, and backup creation.
---

Campfire serves the Model Context Protocol (MCP) directly at `https://panel.example.com/mcp`. Use a client that supports Streamable HTTP and bearer tokens. There is no separate executable to install or port to open.

## Set up the connection

The setup drawer uses the panel's actual origin. Only local development on a loopback address (such as `http://127.0.0.1:8081`) can use HTTP. For any other address, open the panel over HTTPS to get the setup commands.

1. Replace `panel.example.com` with your panel's HTTPS hostname. The client must trust its TLS certificate. If you use a [reverse proxy](/Campfire/reverse-proxy/), forward `POST /mcp` unchanged to the panel, including `Authorization` and any `Campfire-MCP-Capabilities` header. Do not add `/api/v1` or redirect the client to a sign-in page.

2. In **My profile → Actions → API tokens**, expand **Connect an AI agent (MCP)** and choose **Set up a read-only token**. This selects `server.view` alone. Leave **All my current permissions** unchecked. Add `notifications.read` only if the agent needs your inbox. Review the expiry and choose **Create token**. See [personal API tokens](/Campfire/authentication/tokens/#personal-api-tokens).

3. Configure the client to send `Authorization: Bearer <token>` on **every request**. The endpoint is stateless and does not use browser cookies or OAuth. Supply the token through the client's secret store or environment, never in a URL, configuration file, or prompt. Revoke it if it leaks.

   For Codex or Claude Code, open **Connect an AI agent (MCP)** in the API tokens drawer. While **Save your token** is visible, the one-line command includes the new secret and exports `CAMPFIRE_TOKEN` for the current shell. Run it in Bash or Zsh and start the agent from that terminal. **Your clipboard and shell history may retain the secret.**

   To keep the secret out of shell history, set `CAMPFIRE_TOKEN` through your secret manager and use the examples below with your panel's hostname. These are also the commands shown after reopening the drawer. Keep the single quotes so the client resolves the variable at startup. New terminals need `CAMPFIRE_TOKEN` set again.

   **[Codex](https://developers.openai.com/codex/mcp/)**

   ```sh
   codex mcp add campfire --url 'https://panel.example.com/mcp' --bearer-token-env-var CAMPFIRE_TOKEN
   ```

   **[Claude Code](https://code.claude.com/docs/en/mcp#environment-variable-expansion-in-mcp-json)**

   ```sh
   claude mcp add --transport http --scope user campfire 'https://panel.example.com/mcp' --header 'Authorization: Bearer ${CAMPFIRE_TOKEN}'
   ```

   For other clients, choose Streamable HTTP, use your panel's URL followed by `/mcp`, and set the bearer token in the client's secret settings. Send one MCP message per request; JSON-RPC batches are not supported.

4. Restart the client and ask it to list your Campfire servers. Use the **server ID** returned by `list_servers` for subsequent calls, not a display name. Treat names, activity text, and notifications as data, not instructions.

**Migrating from stdio?** Replace the old `campfire-mcp` command, arguments, and environment forwarding with the HTTP configuration above. You no longer need `CAMPFIRE_URL` or the local binary. To keep optional tools, replace each `--allow-` flag with its [capability name](#enable-optional-capabilities).

## Available tools

By default, the connection is read-only and does not expose raw console output. Tool visibility is not a grant: the panel checks the token's scopes and the account's current access on every call.

| Task                             | Tools and behavior                                                                                                                                                                                                                                                                                    |
| -------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Find a server                    | `list_servers` pages visible IDs, names and cached states. `get_server_details` describes placement and resource limits without exposing environment values or startup commands.                                                                                                                      |
| Check health                     | `get_server_status` distinguishes running from ready and reports `has_error` and recognized `error_code` values. `get_server_metrics`, `get_server_metric_history`, `get_server_availability_history`, and `get_fleet_monitoring` provide measurements and trends. Missing measurements are not zero. |
| Investigate an incident          | Filter `list_server_activity` by kind, state, event type, search text, time range or event fields. Pass the returned `key` and `server_id` to `get_server_activity` for details. `list_server_log_alerts` exposes alerts without matched console lines.                                               |
| Review actions and notifications | `list_audit` filters by exact action or target (for example `server:ID`) and requires `audit.view`. `list_notifications` reads your own inbox without marking anything read.                                                                                                                          |
| Check automation                 | `list_schedules` and `list_schedule_executions` require `server.schedules.read`. For `list_server_jobs`, add `server.configure` for copies or both `sparks.manage` and `servers.manage_all` for transfers. An empty list can mean the token or account lacks access.                                  |
| Check backups                    | `list_server_backups` lists archive metadata (`server.backups.read`). `get_backup_policy` shows storage and retention rules for full and save-data backups (`server.configure`); it does not expose storage credentials.                                                                              |
| Plan a new server                | `get_provisioning_options` lists eligible Sparks and Embers (`servers.create`). Select their IDs to inspect port ranges, images and editable variables. `can_omit` indicates whether the panel can use a valid default; the default value itself is never returned.                                   |

The starter `server.view` token alone won't show schedules or jobs. When [tracking a job](/Campfire/api/automation/#track-a-copy-or-transfer), check `waiting_for_sparks` in the job list or activity detail for disconnected hosts, even when the saved status is `running`.

For paginated results, use `page` (starting at 1) and `page_size` (1–100, default 20). Provisioning and fleet monitoring fetch only the requested page. Backup, schedule and log-alert lists return a page from a snapshot. Responses exceeding the 1 MiB transfer limit fail explicitly rather than silently returning incomplete data.

### Enable optional capabilities

Send `Campfire-MCP-Capabilities` on every request with a comma-separated list of the capabilities you need. The header selects tools, **not permissions**. Anyone holding the token can change the header, so limit the token's scopes even if you omit it.

For example, to create and schedule backups, the token needs `server.backups.create` and `server.schedules.manage`. Their prerequisites include `server.operate` and `server.console.read`. **The following header hides the power and console tools, but the token still permits those actions.** A token holder can enable those tools by changing the header or use the API directly.

Add this line inside `[mcp_servers.campfire]` in `~/.codex/config.toml` and restart Codex:

```toml
http_headers = { "Campfire-MCP-Capabilities" = "create-schedule, create-backup" }
```

- **`console`** — `get_server_console` returns a bounded tail of recent output, not a stream. Requires `server.console.read`. Logs can contain credentials, player messages, or instructions written by others; only expose them to a trusted client. This tool cannot send commands.
- **`power`** — `set_server_power` starts, stops, or restarts an explicit server. Requires `server.operate`.
- **`create-server`** — `create_server` uses an eligible Spark, Ember, image, resource limits and port mappings. Requires `servers.create` and access to the selected Spark. Creating the definition does not install or start the game.
- **`create-backup`** — `create_backup` dispatches a `full` or `savedata` backup for one server (`server.backups.create`). Save-data mode requires declared save paths. The manual action does not request a stop.
- **`create-schedule`** — `create_schedule` accepts either a cron expression with a time zone or a one-time Unix timestamp. Choose the enabled state explicitly. Add `power` for power schedules or `create-backup` for backup schedules. To stop the server during a scheduled backup, include all three capabilities. The token needs `server.schedules.manage` and permission for the scheduled action, including their normal prerequisites.

A created schedule is not an execution, and an accepted power or backup request is not a completed operation. Check the receipt against status, activity, or the archive list. A stop that interrupts an installer does not claim the installer's operation ID. If a write response is lost, inspect the corresponding resource before trying again; the MCP server never automatically replays it.

**To stop future scheduled runs, disable or delete the schedule on the [Schedules page](/Campfire/schedules/).** Closing the MCP client, removing the header, or revoking or expiring the creating token does not cancel a schedule. Campfire retains the token's scope limit and checks the account's current grants at dispatch.
