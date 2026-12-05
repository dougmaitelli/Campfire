---
title: Local development
description: Set up Campfire locally, choose between mock and real Sparks, and run the checks for your change.
---

## Start the application

Install Go 1.26 or newer, a C compiler for SQLite/CGO, Node.js 26, pnpm 11.28.5, and Make. From the repository root:

```sh
make dependencies
make dev-mock
```

Open `http://127.0.0.1:8081` and sign in with `admin` / `Campfire-Dev-Password1!`. This runs the real panel against simulated Sparks. You can change the UI or backend without Docker, a game download, or production credentials. Changes to mock data survive automatic backend rebuilds within the session. Stop and rerun `make dev-mock` for a fresh database, including after changing seed data.

Use `make dev` instead when your change depends on real Spark behavior: installing a game, enforcing quotas, running containers, or communicating over the game socket. Follow the [Spark enrollment guide](/Campfire/spark-agent/#install-and-enroll) to connect a node with Docker. A successful mock run is not a live integration check.

## Tests and checks

Start with the smallest test that covers the change. Put regression tests beside the production behavior they protect; use `dev-mock` for manual validation rather than testing its seed data or simulated transitions.

| Change                                       | What to run                                                                                                                                                                                               |
| -------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Go package                                   | Run the affected package, e.g. `go -C backend test -race ./internal/spark/runtime`.                                                                                                                       |
| Repository queries or migrations             | Also run `make test-postgres` with `CAMPFIRE_TEST_POSTGRES` set to a **disposable** database URL with `CREATE SCHEMA` access.                                                                             |
| Frontend logic or components                 | `pnpm --dir web run test:unit` or `pnpm --dir web run test:functional`.                                                                                                                                   |
| Browser interactions, layout, or screenshots | `make test-e2e-docker`. Use the [browser testing guide](https://github.com/dougmaitelli/Campfire/blob/master/e2e/README.md) to run a single flow or update baselines in the canonical Docker environment. |
| Before submitting                            | `make check` runs formatting checks, vet, lint, Go race tests, frontend checks, and the build. Browser, PostgreSQL, and documentation checks are separate.                                                |

## Mock scenarios

Pick a scenario that makes the result of your change visible:

| To validate                     | Try this                                                                                                                                                                                                                                                   |
| ------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Server lifecycle                | **Survival** is running, **Creative** is stopped, **Modded** needs its first install, and **Unavailable** is on an offline Spark.                                                                                                                          |
| Configuration and Ember changes | **Ember update ready · Mock** needs a definition review. **Restart required · Mock** has unapplied runtime settings. In **Deployment sync · Mock**, send `mock-config resume`, then choose **Sync deployment**; `mock-config pause` blocks delivery again. |
| Steam game updates              | Only **Valheim Meadows** starts with **Game update available**; **Valheim Plains** is current. Update Meadows, confirm it stays stopped, then start it and check the badge is gone. Send `mock-steam outdated` in its running console to repeat.           |
| Access boundaries               | Sign in as `observer` for basic operation and read-only schedules on Survival, `viewer` for no assigned servers, or `sam` to sync a deployment without editing its settings. Use the shared mock password.                                                 |
| History and public status       | Use page two of Jobs, Notifications, or Survival Activity to check filters and pagination. Open [the local public status page](http://127.0.0.1:8081/status/mock-status) signed out to compare online, offline, and unknown intervals.                     |

### Game publications and alerts

In Survival’s console, send `mock-game next` to advance the event stream or `mock-game replay` to test deduplication. Use `mock-game pause` and wait 60 seconds to see stale state; `mock-game resume` resumes publishing. To trigger an actionable log alert, start Creative and send `You need to agree to the EULA`. For a real publisher, see the [game integration guide](/Campfire/game-integrations/).

For Discord delivery, open the local viewer URL printed at startup. Survival sends to **server-updates**. Trigger an event, then use **Channel behavior** to simulate rate limits or missing permissions. Switch back to **Normal** before retrying. Mock mode never sends to real Discord.

### Testing two-factor authentication

Sign in as `mfa-demo` with the shared mock password. Use the development-only TOTP key `GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ` (six digits, 30 seconds), or the single-use recovery code `11111111-22222222-33333333-44444444`. As `admin`, use **Users → mfa-demo → Reset user’s 2FA** to test recovery, or open **Active sessions** to test revocation. Restart the mock session to reset these examples. Never use mock credentials outside mock mode.

## Campfire-specific checks

- **Translations:** Update both `web/src/i18n/locales/en.json` and `pt.json`; preserve interpolation names and API identifiers. For backend validation messages, use literal templates with arguments and add the Portuguese entry to `backend/internal/campfire/locale/validation_pt.go`. Run `make test` to catch missing keys and mismatched placeholders.
- **Spark file operations:** Classify new requests in `backend/internal/shared/model/file_execution.go` and check authorization and negotiated capabilities. Test cancellation and conflicts for long operations, and verify whether a failed operation should leave partial files or publish nothing.
- **Crash diagnostics:** To exercise real Docker restart and OOM behavior, have `node:26-bookworm-slim` available locally and run `CAMPFIRE_TEST_CRASH_IMAGE=node:26-bookworm-slim go -C backend test -race ./internal/spark/runtime -run TestLiveDockerCrashEvidenceAcrossAutomaticRestarts -count=1`. This opt-in test does not pull the image.

## Build

`make build` produces `bin/campfire` and `bin/spark` with the panel UI and Spark installer bundles embedded in Campfire. Production hosts do not need Node.js or pnpm.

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

```sh
make dependencies-docs
make docs-dev
```

Open the `/Campfire/` URL printed by Astro. Run `make docs-check` for formatting, lint, and diagnostics, and `make docs-build` to validate the production site and search index. Use `make docs-preview` to inspect the build locally.
