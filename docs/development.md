---
title: Local development
description: Run Campfire locally, exercise mock scenarios, and run the test suites.
---

Use Go 1.26 or newer, a C compiler for SQLite/CGO, Node.js 26, pnpm 11.28.5, and
Make. Docker is needed for real game execution and the canonical browser tests.

## Start the application

```sh
make dependencies
make dev-mock
```

Open `http://127.0.0.1:8081` and sign in with `admin` / `Campfire-Dev-Password1!`.
Mock mode runs the real panel against simulated Sparks, with sample servers,
users, files, backups, and notifications. No Docker or production credentials
are needed. Each new session resets its isolated data; backend rebuilds within
a session preserve panel changes. Starter files are not migrated on rebuild.
After changing their layout or the mock fixture schema, stop and rerun `make dev-mock`
to test with freshly seeded data.

Use `make dev` instead to work with real Spark connections.

The `campfire-mock` entry point composes the panel with
`backend/internal/devmock`. Reusable development and test fixtures live in
`backend/internal/devfixture`; both packages are excluded by the `production`
build tag. The simulator can call panel and Spark implementations directly without
making them shared production packages. Neither regular executable imports the
simulator, even in an untagged development build. The browser harness uses the
same fixtures but keeps its deterministic runtime separate from interactive mock
scenarios. Use `dev-mock` for manual validation. Put automated regression tests
beside the production behavior they protect, using a fixture or fake dependency
as needed rather than testing the simulator’s seed data or transitions.

## Mock scenarios

| Server                    | Useful for testing                                                                 |
| ------------------------- | ---------------------------------------------------------------------------------- |
| Survival                  | Running-server controls, files, schedules, game events/media, and Discord delivery |
| Creative                  | Stopped-server controls, EULA alerts, and full/save-data backups                   |
| Modded                    | First installation and differences between operator and editor access              |
| Unavailable               | Offline-host behavior and queued operations                                        |
| Ember update ready · Mock | Reviewing an updated game definition                                               |
| Restart required · Mock   | Saved configuration that needs a restart                                           |
| Deployment sync · Mock    | Recovering failed configuration delivery                                           |
| First sync · Mock         | A server awaiting its first configuration delivery                                 |

All sample accounts use the shared mock password. Use `observer` for basic
operation and read-only schedules on Survival, `viewer` for an account with no
assigned servers, and `casey` for status-only access to the sync/restart examples.
`sam` can operate and synchronize the sync example without editing its settings.

For SteamCMD updates, **Valheim Meadows** starts running one build behind and **Valheim Plains** starts running on the current build. In **Servers**, look for **Game update available** on Meadows only. Choose **Update game files**, confirm, then start Meadows again: the badge stays cleared. To repeat without resetting mock data, send `mock-steam outdated` in either running Valheim server’s console. The mock never contacts Steam or Docker.

For configuration-delivery recovery, send `mock-config resume` in the
**Deployment sync · Mock** console, then wait for the retry or choose **Sync
deployment**. Use `mock-config pause` to block delivery again. This affects both
servers on the **Configuration recovery** Spark without blocking other operations.

### Public availability history

Open **http://127.0.0.1:8081/status/mock-status** without signing in to inspect
seeded 24-hour availability graphs:

- **Survival:** mostly online, with a short outage and an unknown period.
- **Creative:** recurring offline periods and mixed transition intervals.
- **Modded:** online earlier, then offline for the latter half of the day.
- **Unavailable:** online earlier, then unknown for the last six hours.

The page and history are seeded once, including when upgrading an existing mock
database. Backend rebuilds do not move the timestamps forward, overwrite known
coverage, or recreate deleted examples. Live collection continues from startup;
a new mock session creates fresh examples. These historical scenarios do not
change the servers' current simulated states.

### History pagination

Interactive dev-mock adds older history to exercise numbered pages without
changing the shared browser-test and screenshot fixtures:

| History             | Additional examples                                                                   | Useful checks                                                                                                                 |
| ------------------- | ------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| Jobs                | 125 completed/cancelled copy and transfer jobs                                        | Three pages; **Copy + Completed** also spans multiple pages. Existing pending, running, and failed examples remain available. |
| Notifications       | 125 read/unread account and Survival messages with varied severities                  | Page replacement, unread counts, and **Mark all read** from page two.                                                         |
| Schedule executions | 125 runs across existing and retired schedules/servers                                | Global filters and retained-history access. **Nightly restart** alone has over 50 runs for its details drawer.                |
| Survival Activity   | 125 historical game events, plus the jobs, executions, and server notifications above | Mixed-source pages; **Game + player.joined** also spans multiple pages.                                                       |
| Audit               | 125 entries with different actions, targets, and outcomes                             | **server.start + server:survival** spans multiple pages; test filter resets and browser Back/Forward.                         |

Administrators can see **Retired realm · Pagination** in execution history even
though it has no current server record. Other accounts remain limited to servers
they can currently access. Some Survival runs reference a retired schedule so
schedule deletion can be tested independently of server deletion.

Bulk jobs are terminal and never reserve servers or run background work. Historical
records do not queue external notifications or game publications. New examples
are seeded once per mock database: backend rebuilds preserve read state, edits,
and deleted examples rather than adding duplicates or recreating servers. A new
mock session starts with fresh fixtures.

### Game publications and alerts

Running, online mock servers publish game state and a repeating cycle of player
and announcement events, including a sample screenshot and video clip. Use the
server console to control the publisher:

| Command            | Behavior                                                        |
| ------------------ | --------------------------------------------------------------- |
| `mock-game pause`  | Stop publishing; state becomes stale after 60 seconds.          |
| `mock-game resume` | Resume publishing.                                              |
| `mock-game next`   | Advance to the next event on the next heartbeat, unless paused. |
| `mock-game replay` | Resend the last event with the same ID to test deduplication.   |

Stopping the server stops its publisher; starting or restarting begins a new
session. Creative includes a sample EULA issue under **Needs attention**. To
trigger it in a new run, send `You need to agree to the EULA` in its mock console.

The simulator is useful for panel development but does not exercise the real
Spark socket. Mod and adapter authors should use the
[game integration guide](/Campfire/game-integrations/) and test against a real Spark.

### Discord

Mock mode uses a local fake Discord API and never sends integration requests to
real Discord. Startup prints the viewer URL and test token:

```text
Mock Discord: http://127.0.0.1:8080/mock/discord
Bot token:    campfire-test-discord-token
```

Survival starts with notifications and a live card in **server-updates**. Use
`mock-game next`, power actions, or backups to generate messages. The viewer shows
embeds, images, and playable clips. **Delete message** can test recreation of a
missing live card; ordinary notifications are not recreated.

Use **Channel behavior** to simulate missing permissions, rate limits, or an
unavailable provider. Return the channel to **Normal** before retrying failed
work. The **read-only** channel always lacks Send Messages.

The simulated inbox and failure settings reset on backend rebuilds; saved panel
integration settings survive. A new mock session resets both. Use `make dev`
with a real bot in a private Discord server for a live integration check.

## Panel translations

Keep `web/src/i18n/locales/en.json` and `pt.json` in sync. Translate the surrounding sentence, not interpolation names, component tags, command examples, or API identifiers. The catalog test checks nested keys and placeholders; `e2e/language.spec.ts` exercises language negotiation at sign-in and saved account preferences using labels from an installed catalog. Test the selection, formatting, and fallback behavior rather than hardcoding translated wording.

For a backend validation message, use a literal template with `internal/shared/validation` and add its Portuguese counterpart to `internal/campfire/locale/validation_pt.go`. Pass names, paths, numbers and nested diagnostics as arguments rather than concatenating them into the template. Use `Detail` or `Failure` to retain a domain error for `errors.Is`. Format for the recipient only at the user-facing boundary; logs and stored definitions keep their original text. The Go catalog test catches missing translations and changed format arguments.

## Panel themes

Built-in themes live in `web/src/themes/builtins/`. They use the same version 1 manifest format and validator as operator-installed themes (`backend/internal/campfire/themes`). Campfire supplies the default palette. The panel bundles the built-ins in `web/src/themes/builtins.css`, so they work without a catalog request. Installed themes are loaded at startup and served through the public theme catalog.

See [installed panel themes](/Campfire/configuration/#installed-panel-themes) for the manifest fields, examples, and installation instructions.

## Adding a server file operation

Declare the wire operation in `backend/internal/shared/model` and classify its request in `file_execution.go`. Unknown operations fail closed on Spark; the architecture test checks every declared operation. Keep authorization and capability checks at their existing API and protocol boundaries.

- Use **inline** for short requests such as a no-replace rename. For recursive or potentially long synchronous mutations, use an **exclusive worker**. Spark’s `agent/file_coordinator.go` bounds workers and rejects conflicting commands before they can block the command reader. Read scans and folder measurements have separate budgets.
- For a **new result that must appear all at once**, use **staged build**. Add the builder to `runtime/fileops/staged_build.go`; write the payload inside the supplied private stage and return an error on failure. The coordinator pins the destination parent, checks cancellation, publishes without replacement and cleans up. Copy and compression (including progress sessions) use this path. Do not implement publication in the builder.
- Use **session** for commands that observe, resolve or cancel an existing progress workflow. Archive startup, backup listing and requests that may reconcile disk quota use the shared **exclusive worker** so they cannot block the command reader. A session that builds an atomic result calls the same staged-build entry point. Do not stage in-place operations as a side effect of making them asynchronous: moves are atomic renames, deletion is in-place, and extraction currently promises to retain completed and partial writes even for a new folder. Fresh extraction publishes an empty directory and writes through its pinned handle, not through the public name. Revision-checked edits and resumable uploads retain their own replacement and custody rules.

Test the handler’s own semantics. Worker isolation and atomic publication also have shared contract tests: `agent/search_dispatch_test.go` and `runtime/fileops/staged_build_test.go`.

## Tests and checks

| Suite                     | Location                            | What to cover                                                                            |
| ------------------------- | ----------------------------------- | ---------------------------------------------------------------------------------------- |
| Go tests                  | `*_test.go` beside backend packages | Backend behavior, authorization, and persistence                                         |
| Frontend unit tests       | `web/tests/unit/`                   | Isolated TypeScript logic                                                                |
| Frontend functional tests | `web/tests/functional/`             | Component behavior and interactions with Testing Library and jsdom                       |
| Browser tests             | `e2e/`                              | Playwright flows against the built application, native browser behavior, and screenshots |

```sh
pnpm --dir web run test:unit
pnpm --dir web run test:functional
make test                 # Go race tests, frontend type checks, and behavior tests
make test-e2e-docker       # Browser flows and strict screenshot comparisons
make lint                 # Go and frontend lint
make format-check         # Go and frontend formatting checks
make check                # Full formatting, vet, lint, test, and build checks
```

Add coverage to the suite that matches the behavior being changed. See the
[browser testing guide](https://github.com/dougmaitelli/Campfire/blob/master/e2e/README.md)
for running targeted browser tests and maintaining screenshot baselines.

### Live Docker crash diagnostics

The opt-in runtime test verifies nonzero exits, Docker automatic restarts, console
capture, a real OOM kill, and a survived child OOM followed by a clean stop. It requires a local Docker daemon and an already
available Node image; it does not pull images. It creates temporary containers
with no host mounts or network, a 64–128 MiB memory limit, and a process limit, and
removes them afterward.

```sh
cd backend
CAMPFIRE_TEST_CRASH_IMAGE=node:26-bookworm-slim go test -race ./internal/spark/runtime \
  -run TestLiveDockerCrashEvidenceAcrossAutomaticRestarts -count=1
```

## Build

Run `make build` to produce `bin/campfire` and `bin/spark`, including the embedded
UI and installer bundles. Production hosts do not need Node.js or pnpm.

### Managed SteamCMD installer

`deploy/steamcmd/Dockerfile` builds the Linux/amd64 installer. Release packaging publishes `ghcr.io/dougmaitelli/campfire-steamcmd:<version>` first, then embeds its immutable `@sha256:…` reference into the standalone and bundled Spark binaries. Make the GHCR package public on first publication so Sparks can pull it anonymously. Release CI does not run SteamCMD or install game files. There is no installer service in Compose.

Source builds deliberately omit the capability unless built with a pin, e.g. `make build-spark STEAMCMD_IMAGE=registry.example/campfire-steamcmd@sha256:<digest>`. Use the digest from pushing the image to your registry, not a local Docker image ID. A local installer smoke test uses `docker build --platform linux/amd64 -t campfire-steamcmd:test deploy/steamcmd`, then runs `docker run --rm -v valheim-test:/mnt/server campfire-steamcmd:test 896660` twice. The second, fresh container should report the app already up to date, retaining `steamapps/appmanifest_896660.acf` on the volume. Real installation requires Valve network access and several GB of free space.

## Documentation site

The Astro and Starlight site is a separate package in `docs/`:

```sh
make dependencies-docs
make docs-dev
```

Open the `/Campfire/` URL printed by Astro. Changes reload automatically.

```sh
make docs-check           # Formatting, ESLint, and Astro diagnostics
make docs-build           # Production site and search index
make docs-preview         # Preview the production build
```

Use `pnpm --dir docs run format` to format documentation sources. Screenshots come
from the root `screenshots/` directory.

Pull requests validate the site. Pushes to `master` deploy it through GitHub
Actions; the repository's Pages source must be **GitHub Actions**. Version tags
validate the docs without replacing the live site.

Mock mode seeds three example login sessions for `admin` (Chrome on Windows,
Firefox on macOS, and Safari on iPhone). Open **Active sessions** in the account
menu to try individual and bulk sign-out. These examples are seeded once, including
when upgrading an existing mock database; revocations persist across restarts.
They expire normally and are recreated when starting with a fresh mock database.

### Testing two-factor authentication

Mock mode also seeds `mfa-demo` with the standard mock password
`Campfire-Dev-Password1!`. Add the deliberately public development-only setup key
`GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ` to an authenticator using six digits and a
30-second period. A second device, **Backup tablet**, uses
`JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP` with the same settings. You can also use its single recovery code
`11111111-22222222-33333333-44444444` once. Never use these fixture credentials
outside mock mode.

Use `admin` to test **Users → mfa-demo → Reset user’s 2FA**. The reset persists
across mock restarts, and `mfa-demo` can then sign in with its password alone.
Open **My profile → Two-factor authentication** to test fresh enrollment. A fresh
mock database restores the original fixture.
