# Browser tests and screenshots

The Playwright UI specs exercise the real built frontend, API, authentication,
and SQLite repositories. A standalone Go harness simulates only Spark operations.
The shared `backend/internal/devfixture` seed also powers dev-mock:
accounts, roles, nodes, servers, the Ember and artwork, notifications, console logs,
game files, and real archive contents come from the same definitions. Tests use
a fixed clock and isolated state; dev-mock keeps its live, persistent simulation.
It uses temporary databases, binds to loopback, and resets before every test.
The harness is excluded from production builds. Do not point these tests at a
development or production instance.

Browser specs, shared screen helpers, fixtures, Playwright configs,
package dependencies, runner scripts, and reports are self-contained in `e2e/`.
The Go harness stays in `backend/e2e/` so it can use the backend module and
internal packages. The root `screenshots/` directory contains the single set of
images used for both documentation and visual regression baselines. Page and
viewport captures live in `screenshots/pages/`; element-only captures live in
`screenshots/crops/`.

Confirmation dialogs use cropped desktop screenshots only. Check their mobile
layout and interactions with assertions without adding mobile screenshot baselines.

From the repository root, with Docker and Node installed:

```sh
make test-e2e
make screenshots
```

Both commands run the same Linux/amd64 Playwright image as CI, using the exact
Playwright version in `e2e/package.json`. To check a single spec without running
the suite:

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
sh e2e/scripts/docker.sh --update-snapshots backup-progress.spec.ts
```

Review the changed images and rerun the same spec without `--update-snapshots`.
Use `make screenshots` only when you intend to refresh the whole suite.

Use browser assertions for behavior, content, accessibility, and control states.
Use screenshot comparisons for appearance, including sizing, spacing, alignment,
colors, overflow, and visual ordering. Avoid coordinate measurements, computed
style comparisons, and assertions about styling classes or decorative markup.

Fixtures fix browser time, locale, timezone, and viewport; use stable IDs and seed
data; block unexpected external requests; and fail on browser exceptions and server
errors. Real session cookies survive a post-login fixture reset so screenshots do
not contain varying login audit timestamps. Tests run serially because they share
one disposable backend. No developer configuration or infrastructure credentials
are read by the harness.

CI publishes the HTML report, failure screenshots, traces, and videos as the
`browser-test-results` artifact. Use `pnpm --dir e2e exec playwright show-report`
to inspect a local report. For native interaction debugging, install Go and Node,
run `pnpm install --frozen-lockfile` in `web/` and `e2e/`, then run
`pnpm --dir e2e exec playwright install chromium` and `pnpm --dir e2e run test:e2e:ui`.
Outside the Docker runner, Playwright skips snapshot comparisons and updates;
native fonts or browsers cannot overwrite the shared baselines by accident.
