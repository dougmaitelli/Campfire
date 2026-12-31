---
title: Local development
description: Set up Campfire locally, choose between mock and real Sparks, and run the checks for your change.
---

## Start the application

Use **macOS or Linux** for the mock panel and frontend work. Use **Linux** for
the standalone Spark, full backend checks, and `make build`.

Install Go 1.26 or newer, a C compiler for SQLite/CGO, Node.js 26, pnpm 11.29.1, and Make. On macOS, the Xcode Command Line Tools provide the compiler and Make.

Each `make dev-mock` launch **deletes the contents of `data/mock`** and seeds
a fresh database and Spark files. Automatic rebuilds keep your changes.
Before starting, unmount anything inside `data/mock` and copy any files you
want to keep elsewhere. Then run from the repository root:

```sh
make dependencies
make dev-mock
```

Port 8081 serves the web panel and proxies `/api`, `/mcp`, and the [mock Discord viewer](http://127.0.0.1:8081/mock/discord).

Open `http://127.0.0.1:8081` and sign in with `admin` / `Campfire-Dev-Password1!`. Each mock Spark has its own directory under `data/mock`. Uploads, archive extraction and conflict resolution, backups, restores, and transfers use Spark’s normal file operations on real local files. The panel talks to these nodes in-process. No Docker daemon, Spark TLS credentials, game download, or elevated privileges are required.

Mock files follow the host filesystem’s rules. On a typical case-insensitive Mac volume, `World` and `world` refer to the same name. Use Linux to check case-sensitive paths, bind mounts, and production Spark behavior. The standalone Spark agent still requires Linux.

## Test with a real Spark

Use a real Spark for installers, running games, Docker restarts, kernel-enforced
disk quotas, and game sockets. Mock mode simulates the host and containers.

`make dev` starts the panel and frontend **without Spark packages**. It can use
an enrolled Spark, but the guided installer and bundled updates need a panel
built with `make build`.

For a local setup, use a dedicated Linux test machine with Docker Engine, the
Docker CLI, systemd, curl, base64, and sudo. The installer sets up a system
service, so don't use a host that already runs a production Spark. Stop any
development runner and, after `make dependencies`, run from the repository root:

```sh
make build
./bin/campfire --agent-listen 127.0.0.1:8443
```

1. Open `http://127.0.0.1:8080`. On first run, create the administrator using
   the setup token printed in the terminal. Mock credentials do not apply.
2. In **Sparks**, [create and enroll a Spark](/Campfire/spark-agent/#install-and-enroll).
   Check that the agent URL is `https://127.0.0.1:8443` and run the generated
   command in a second terminal on the same machine. Confirm the Spark connects.
3. To switch to automatic rebuilds, stop `./bin/campfire`, leave the Spark
   service running, and run `CAMPFIRE_AGENT_LISTEN=127.0.0.1:8443 make dev`
   from the same directory. Open `http://127.0.0.1:8081` and sign in with the
   account you created.

Both panels use `data/panel.db` and the identities in `data/` by default.
Keep the same database, data directory, and agent URL so Spark can reconnect.
Run only one panel at a time. `make dev` does not rebuild the installed Spark.

## Naming conventions

Choose the spelling for the layer you're working in. For example, a Go field
`CPULimit` maps to `cpu_limit` in JSON and SQL. The TypeScript response type
keeps `cpu_limit`, but a React component takes a `cpuLimit` prop.

- **Go:** Use `PascalCase` for exported identifiers and `camelCase` for private
  ones. Keep initialisms together: `ServerID`, `serverID`, `parseURL`.
- **TypeScript:** Use `camelCase` for locals, functions and props, `PascalCase`
  for types and components, and `UPPER_SNAKE_CASE` for shared constants.
  Start a local with `api` or `url`, but write `serverID` and `previewURL` when
  the initialism comes later. Keep library names such as React's `useId`.
- **HTTP and JSON:** Use lowercase `kebab-case` for compound path segments
  (`/status-pages`) and `snake_case` for query parameters (`page_size`) and
  JSON fields (`server_id`). Route placeholders such as `{pageID}` are Go
  names, not literal URL segments. Use `snake_case` for MCP tool names.
- **Audit and permissions:** Separate parts with dots and words within a part
  with underscores, as in `ember.check_update` and `servers.manage_all`.
- **Database:** Use plural `snake_case` table names and `snake_case` columns.
  Name ordinary indexes `idx_<table>_<columns_or_purpose>` and unique indexes
  `uidx_<table>_<columns_or_purpose>`. Use the physical table name, as in
  `idx_schedule_runs_schedule_state` and `uidx_servers_name`. Don't rename
  database-managed indexes for primary keys or constraints.
- **Configuration:** Use `UPPER_SNAKE_CASE` for environment and Ember variable
  names, and `kebab-case` for CLI flags (`CAMPFIRE_ALERT_CPU_PERCENT` and
  `--alert-cpu-percent`).

Keep existing [theme keys](/Campfire/theme-development/), translation keys,
third-party formats and user-defined map keys in their own conventions. When
changing a published name, account for existing clients and stored data.
Test that upgrades and new installations agree.

Run `make test-go` for the backend naming checks and `make lint-frontend`
for TypeScript. These checks are also part of `make check`.

## Commits and pull requests

Use Conventional Commits for pull request titles and direct commits to `master`, for example `fix(spark): restore the deployed configuration` or `feat: add a backup schedule`. Mark breaking changes with `!` before the colon in the PR title, even if a commit already includes a `BREAKING CHANGE:` footer.

In a Linux checkout, run `make hooks` to install or refresh the [shared commit and push checks](https://github.com/dougmaitelli/gh-actions#install-local-hooks). The push hook runs `make pre-push` to check backend formatting, `go vet`, and `golangci-lint` using the Go version in `backend/go.mod`. These checks include the Linux-only Spark CLI.

## Tests and checks

Start with the smallest test that covers the change. Put regression tests beside the production behavior they protect; use `dev-mock` for manual validation rather than testing its seed data or simulated transitions.

On macOS or Linux, run `make test-frontend` for frontend type checks and tests,
or use the narrower commands below. The Linux-only targets overlap: choose
`make pre-push` for backend checks without tests, `make test-backend` for
backend tests, `make test` for backend and frontend tests, or `make build`
for a build. Before submitting, run `make check` instead. It includes both
`make test` and `make build`. A successful mock run does not exercise the
standalone Spark CLI.

| Change                                       | What to run                                                                                                                                                                                         |
| -------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Go package                                   | Run the affected package, e.g. `go -C backend test -race ./internal/spark/runtime`.                                                                                                                 |
| Repository queries or migrations             | Also run `make test-postgres` with `CAMPFIRE_TEST_POSTGRES` set to a **disposable** database URL with `CREATE SCHEMA` access.                                                                       |
| Frontend logic or components                 | `pnpm --dir web run test:unit` or `pnpm --dir web run test:functional`.                                                                                                                             |
| Browser interactions, layout, or screenshots | `make test-e2e`. Use the [browser testing guide](https://github.com/dougmaitelli/Campfire/blob/master/e2e/README.md) to run a single flow or update baselines in the same Docker environment as CI. |
| Plugin SDK or examples                       | Check the [build and test prerequisites](/Campfire/plugins/examples/#build-and-test), then run `make test-plugin-sdk` as CI does.                                                                   |
| Before submitting                            | `make check` runs formatting checks, vet, lint, Go race tests, frontend checks, and the build. Browser, PostgreSQL, plugin SDK, and docs checks are separate.                                       |

### Panel API reference

`node docs/scripts/check-api-reference.mjs` checks every method and path in `routes.go` against the reference tables in `docs/api/`. For [console snippets](/Campfire/api/servers/#console-snippets) only, it also resolves each registered server permission and compares the JSON examples with the tagged fields in the POST input and `ConsoleSnippet`. Keep one row per method, use `—` for no request body, and show one item in the list response.

Run `node --test docs/scripts/check-api-reference.test.mjs` to exercise the drift checks. Run `go -C backend test ./internal/campfire/api -run '^TestConsoleSnippetReference$' -count=1` to replay the create, list, and delete examples through the router. The Go test checks the status and full JSON response with the documented scope and verifies that console read access alone is denied.

## Mock scenarios

In a fresh `make dev-mock` world, three example jobs reserve four servers.
Open **Jobs** and cancel the job that affects your scenario:

- Before sending commands to **Survival** or installing **Modded**, cancel the running copy from Survival to Modded.
- Before starting **Creative**, cancel its failed transfer.
- Before testing offline configuration changes on **Unavailable**, cancel its pending transfer. It blocks even settings-only copies.

Wait for each job you cancel to show **Cancelled**. The Docker demo skips these jobs.

Pick a scenario that makes the result of your change visible:

| To validate                     | Try this                                                                                                                                                                                                                                                   |
| ------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Server lifecycle                | **Survival** is running, **Creative** is stopped, **Modded** needs its first install, and **Unavailable** is on an offline Spark.                                                                                                                          |
| Configuration and Ember changes | **Ember update ready · Mock** needs a definition review. **Restart required · Mock** has unapplied runtime settings. In **Deployment sync · Mock**, send `mock-config resume`, then choose **Sync deployment**; `mock-config pause` blocks delivery again. |
| Steam game updates              | Only **Valheim Meadows** starts with **Game update available**; **Valheim Plains** is current. Update Meadows, confirm it stays stopped, then start it and check it is current. Send `mock-steam outdated` in its running console to repeat.               |
| Runtime image updates           | Send `mock-runtime outdated` in a running server’s console. Choose **Update runtime image** and repeat to check the unchanged result. Stop before updating to test a stopped server.                                                                       |
| Access boundaries               | Sign in as `observer` for basic operation and read-only schedules on Survival, `viewer` for no assigned servers, or `sam` to sync a deployment without editing its settings. Use the shared mock password.                                                 |
| History and public status       | Use page two of Jobs, Notifications, or Survival Activity to check filters and pagination. Open [the local public status page](http://127.0.0.1:8081/status/mock-status) signed out to compare online, offline, and unknown intervals.                     |

In a fresh mock world, open **Plugins** to [review an update](/Campfire/plugins/#check-for-updates) for **Game feed**. **Backup feed · Mock** is current and **Offline alerts · Mock** shows a failed check. Mock checks never contact a publisher, even for packages you upload.

### Game publications and alerts

If you're using a fresh mock world, [cancel the example jobs](#mock-scenarios) first.

In Survival’s console, send `mock-game next` to advance the event stream or `mock-game replay` to test deduplication. Use `mock-game pause` and wait 60 seconds to see stale state. `mock-game resume` continues the same session; restarting the game starts a new, unpaused session. To trigger an actionable log alert, start Creative and send `You need to agree to the EULA`. For a real publisher, see the [game integration guide](/Campfire/game-integrations/).

For Discord delivery, open the local viewer URL printed at startup. Survival sends to **server-updates**. Trigger an event, then use **Channel behavior** to simulate rate limits or missing permissions. Switch back to **Normal** before retrying. Mock mode never sends to real Discord.

### Testing two-factor authentication

Sign in as `mfa-demo` with the shared mock password. Use the development-only TOTP key `GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ` (six digits, 30 seconds), or the single-use recovery code `11111111-22222222-33333333-44444444`. As `admin`, use **Users → mfa-demo → Reset user’s 2FA** to test recovery, or open **Active sessions** to test revocation. Stop and rerun `make dev-mock` to restore the examples. Never use mock credentials outside mock mode.

## Campfire-specific checks

- **Translations:** Shared web catalogs in `web/src/i18n/locales/` define the supported languages. Keep file browser groups in `web/src/components/files/locales/` with a matching file for each language. Each group belongs in only one catalog. Backend catalogs live in `backend/internal/shared/locales/`. Run `make test` to check keys and placeholders.
- **Spark file operations:** Classify new requests in `backend/internal/shared/model/file_execution.go` and check authorization and negotiated capabilities. Test cancellation and conflicts for long operations, and verify whether a failed operation should leave partial files or publish nothing.
- **MCP:** The integration test exercises the panel’s `/mcp` endpoint over Streamable HTTP. It runs with the regular Go tests in `make test-backend`; no build tags are needed.
- **Crash diagnostics:** To exercise real Docker restart and OOM behavior, have `node:26-bookworm-slim` available locally and run `CAMPFIRE_TEST_CRASH_IMAGE=node:26-bookworm-slim go -C backend test -race ./internal/spark/runtime -run TestLiveDockerCrashEvidenceAcrossAutomaticRestarts -count=1`. This opt-in test does not pull the image.

## Releases

See the [monthly dependency release guide](https://github.com/dougmaitelli/gh-actions#schedule-monthly-patch-releases) for release criteria, previews, and recovery.

## Build

On Linux, `make build` produces `bin/campfire` and `bin/spark`. Campfire embeds the panel UI and Spark installer bundles for Linux amd64 and arm64 and serves MCP directly. Production hosts do not need Node.js or pnpm.

Linux/amd64 Sparks use `ghcr.io/dougmaitelli/campfire-images/steamcmd:latest` for managed SteamCMD installations. Reinstall/update operations pull the current image; ordinary game starts do not run the installer. There is no installer build argument or digest-resolution step in Campfire release CI. The GHCR package must be published with public visibility before using SteamCMD installations, but is not needed to build Campfire.

Runtime images and the managed installer live in [campfire-images](https://github.com/dougmaitelli/campfire-images). To validate installer changes from a sibling checkout, run this optional local check. It needs Steam access and several GB of disk space:

```sh
docker build --platform linux/amd64 --target steamcmd -t campfire-steamcmd:test ../campfire-images
volume=$(docker volume create)
docker run --rm -v "$volume:/mnt/server" campfire-steamcmd:test 896660
docker run --rm -v "$volume:/mnt/server" campfire-steamcmd:test 896660
docker volume rm "$volume"
```

The second container should reuse the Valheim installation; if Steam hasn’t released a newer build, it should report that the game is already up to date.

## Documentation site

Write guides around what people want to do, the permissions they need, and
what happens if an action succeeds, fails, or is interrupted. Name a page,
action, or shortcut when it helps someone find or complete a task. For example,
write “Check CPU and memory usage in **Console**,” not “Look for the tiles
below the terminal.”

Leave layout, styling, and transient messages to browser tests and screenshots.
Update a guide when a change affects what readers must do or how they interpret
a result, not just because a control moved.

```sh
make dependencies-docs
make docs-dev
```

Open the `/Campfire/` URL printed by Astro. Run `make docs-check` for formatting, lint, and diagnostics, and `make docs-build` to validate the production site and search index. Use `make docs-preview` to inspect the build locally.
