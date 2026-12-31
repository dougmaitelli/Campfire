# Browser tests and screenshots

The Playwright specs exercise the built frontend, API, authentication, and SQLite
repositories. Each fixture Spark has its own configuration store, runtime manager,
and on-disk files. Transfers, archive creation, extraction, and backup restoration
use the production implementations. Container commands and Spark connections
are local substitutes; the harness needs no Docker daemon, TLS keys, or privileges.
Docker is used separately to reproduce CI's browser and fonts.
Local nodes account for game-data files but do not enforce kernel disk quotas.

`make dev-mock` resets the database and node data at launch, adds examples,
and keeps changes through automatic rebuilds. The browser harness binds to
loopback and resets its database and nodes together between tests. Fixture
dates stay fixed while runtime operations advance. A successful action submission
is not completion: wait for its operation or job before inspecting the result.
Tests can hold an installer to exercise cancellation without racing its exit.
Never point browser tests at a development or production instance.

Prefer Go tests for business rules and permission matrices, frontend unit tests
for state combinations, and component tests for mocked API outcomes. Use
Playwright for real journeys, browser interactions, integration boundaries, and
screenshots. Resize at visual checkpoints instead of repeating a whole workflow.
Advance browser-owned polling with `page.clock` where possible; wait for real
server operations to finish.

New servers start uninstalled. The game file API reports no volume until
installation starts and reports busy while the installer owns it. An idle,
uninstalled server can receive a portable backup, but backups are busy during
installation. Successful installs, updates, and reinstalls leave the server
`stopped`; wait for that state before sending `start`.
Only a clean reinstall clears existing game files. The seeded servers are already installed.
`POST /__test/reset` with `X-Campfire-E2E: reset` restores the normal seeded
inventory by default (`profile=normal`). Use `profile=empty` for the same fixed
clock, accounts, Sparks, and Minecraft Ember but no servers. The launch recorder
uses `profile=launch`: the same empty inventory and install/start lifecycle,
but with wall-clock timestamps, slower installer output, a sample Minecraft
session, and no simulated Spark update announcements. An unknown profile
returns 400 without changing the world or its sessions.

Browser specs, shared screen helpers, fixtures, Playwright configs,
package dependencies, runner scripts, and reports are self-contained in `e2e/`.
The Go harness stays in `backend/e2e/` so it can use the backend module and
internal packages. The root `screenshots/` directory contains the single set of
images used for both documentation and visual regression baselines. Page and
viewport captures live in `screenshots/pages/`; element-only captures live in
`screenshots/crops/`.

Confirmation dialogs use cropped desktop screenshots only. Check their mobile
layout and interactions with assertions without adding mobile screenshot baselines.

With Docker and Node installed, run the browser tests and compare screenshots
against the existing baselines from the repository root:

```sh
make test-e2e
```

The Docker runner uses the same Linux/amd64 Playwright image as CI, with the
exact Playwright version in `e2e/package.json`. To check a single spec without
running the suite:

```sh
sh e2e/scripts/docker.sh backup-progress.spec.ts
```

`screens.ts` defines shared page and drawer interactions. `ui.spec.ts` uses those
interactions for browser assertions and screenshot comparisons, including login,
server console, file browser, and per-server backup tabs. Add new screenshots to
these specs so documentation and regression tests always use the same UI states.

The shared `screenshot(page, name)` helper stores page captures in `pages/`.
Pass a drawer, dialog, or component locator as the third argument to capture it
in `crops/`.
Drawer captures include the header, complete content, and footer; the helper
temporarily increases the viewport height when needed and restores it afterwards.
Full-page captures must not include an open drawer or dialog.
Direct assertions use directory segments matching their target, for example
`toHaveScreenshot(["crops", "file-actions-mobile.png"])`. Mobile variants use the
same filename with a `-mobile` suffix. Mobile page captures include the full
scroll area at the mobile viewport width; drawer captures include all content.

The shared actions menu has one representative crop. Check other menus and
mobile variants with interaction assertions instead of duplicating screenshots.

Visual baselines live under the root `screenshots/` directory. Comparison runs
do not create missing baselines. To update snapshots for an intentional change:

```sh
sh e2e/scripts/docker.sh backup-progress.spec.ts --update-snapshots=changed
```

Review the changed images and rerun the same spec without `--update-snapshots`.
Use `make screenshots` only when you intend to refresh the whole suite.
Snapshot updates must use the Docker-built server. The `--prebuilt` shortcut
is for comparisons only: a host build can produce different archive sizes.

Use browser assertions for behavior, content, accessibility, and control states.
Use screenshot comparisons for appearance, including sizing, spacing, alignment,
colors, overflow, and visual ordering. Avoid coordinate measurements, computed
style comparisons, and assertions about styling classes or decorative markup.

Fixtures fix browser time, locale, timezone, and viewport; use stable IDs and seed
data; block unexpected external requests; and fail on browser exceptions and server
errors. Each test starts with a fresh backend. Use `login(page)` to open the
dashboard or `loginWithAPI(page.request)` before navigating directly to a page.
Both use real session cookies. Exercise the sign-in form in authentication tests.
Only the Audit screenshot resets again to remove the login timestamp while
retaining the session. No developer configuration or infrastructure credentials
are read by the harness.

CI splits the suite across three isolated runners. Each shard runs serially
against its own copy of the same server and UI. To reproduce one shard locally,
run `sh e2e/scripts/docker.sh --shard=1/3`, replacing `1` with the shard number.
Each `browser-test-results-<shard>` artifact contains the HTML report, failure
screenshots, traces, and videos. Use `pnpm --dir e2e exec playwright show-report`
to inspect a local report.

For native interaction debugging, install the
[local development prerequisites](../docs/development.md#start-the-application),
then run from the repository root:

```sh
make dependencies
pnpm --dir e2e exec playwright install chromium
pnpm --dir e2e run test:e2e:ui
```

Outside the Docker runner, Playwright skips snapshot comparisons and updates;
native fonts or browsers cannot overwrite the shared baselines by accident.
