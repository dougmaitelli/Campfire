---
title: Connect a local MCP client
description: Diagnose Campfire servers from a local MCP client and opt in to power controls or server, schedule, and backup creation.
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

By default, the connection is read-only and does not expose raw console output. Tool visibility is not a grant: the panel checks the token's scopes and the account's current access on every call.

| Task                             | Tools and behavior                                                                                                                                                                                                                                                                                    |
| -------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Find a server                    | `list_servers` pages visible IDs, names and cached states. `get_server_details` describes placement and resource limits without exposing environment values or startup commands.                                                                                                                      |
| Check health                     | `get_server_status` distinguishes running from ready and reports `has_error` and recognized `error_code` values. `get_server_metrics`, `get_server_metric_history`, `get_server_availability_history`, and `get_fleet_monitoring` provide measurements and trends. Missing measurements are not zero. |
| Investigate an incident          | Filter `list_server_activity` by kind, state, event type, search text, time range or event fields. Pass the returned `key` and `server_id` to `get_server_activity` for details. `list_server_log_alerts` exposes alerts without matched console lines.                                               |
| Review actions and notifications | `list_audit` filters by exact action or target (for example `server:ID`) and requires `audit.view`. `list_notifications` reads your own inbox without marking anything read.                                                                                                                          |
| Check automation                 | `list_schedules`, `list_schedule_executions`, and `list_server_jobs` show visible schedules, attempts and jobs. In the job list and activity detail, `waiting_for_sparks` identifies disconnected hosts blocking a job even when its saved status is `running`.                                       |
| Check backups                    | `list_server_backups` lists archive metadata (`server.backups.read`). `get_backup_policy` shows storage and retention rules for full and save-data backups (`server.configure`); it does not expose storage credentials.                                                                              |
| Plan a new server                | `get_provisioning_options` lists eligible Sparks and Embers (`servers.create`). Select their IDs to inspect port ranges, images and editable variables. `can_omit` indicates whether the panel can use a valid default; the default value itself is never returned.                                   |

Numbered tools use `page` (starting at 1) and `page_size` (1–100, default 20). Provisioning and fleet monitoring fetch only the requested page from the panel. Backup, schedule and log-alert lists page a panel snapshot locally. Responses exceeding the 1 MiB transfer limit fail explicitly rather than silently returning incomplete data.

### Enable optional capabilities

Add only the flags you need to your client's executable arguments and restart the client. For example, `args = ["--allow-create-schedule", "--allow-create-backup"]` in the Codex entry enables creating backups and scheduling them without enabling power controls or console output.

| Flag                      | Capability                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| ------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `--allow-console`         | `get_server_console` returns a bounded tail of recent output, not a stream. Requires `server.console.read`. Logs can contain credentials, player messages, or instructions written by others; only expose them to a trusted client. It cannot send commands.                                                                                                                                                                                       |
| `--allow-power`           | `set_server_power` starts, stops, or restarts an explicit server. Requires `server.operate`.                                                                                                                                                                                                                                                                                                                                                       |
| `--allow-create-server`   | `create_server` uses an eligible Spark, Ember, image, resource limits and port mappings. Requires `servers.create` and access to the selected Spark. Creating the definition does not install or start the game.                                                                                                                                                                                                                                   |
| `--allow-create-backup`   | `create_backup` dispatches a `full` or `savedata` backup for one server (`server.backups.create`). Save-data mode requires declared save paths. The manual action does not request a stop.                                                                                                                                                                                                                                                         |
| `--allow-create-schedule` | `create_schedule` accepts either a cron expression with a time zone or a one-time Unix timestamp. Choose the enabled state explicitly. Power schedules also require `--allow-power`; backup schedules require `--allow-create-backup`. Stopping a server during a scheduled backup additionally requires `--allow-power`. The token needs `server.schedules.manage` and permission for the scheduled action, including their normal prerequisites. |

A created schedule is not an execution, and an accepted power or backup request is not a completed operation. Check the receipt against status, activity, or the archive list. A stop that interrupts an installer does not claim the installer's operation ID. If a write response is lost, inspect the corresponding resource before trying again; the MCP server never automatically replays it.

**To stop future scheduled runs, disable or delete the schedule in the [Schedules page](/Campfire/schedules/).** Closing the MCP client, removing its flags, or revoking or expiring the creating token does not cancel a schedule. Campfire retains the token's scope limit and checks the account's current grants at dispatch.
