import type { Page } from "@playwright/test";
import { test, expect, runtimeStatus, screenshot } from "./fixtures";
import { readAuthenticatedSession } from "./auth";
import type { MonitoringSnapshot } from "../web/src/api/monitoring";
import type { RuntimeStatus } from "../web/src/api/runtime";
import { Permission } from "../web/src/contracts/permissions";
import {
  expandServerUpdates,
  login,
  mockServerStatus,
  openServerJob,
} from "./screens";
import type { ServerJob } from "../web/src/api/jobs";
import {
  JobType,
  OperationState,
  RuntimeErrorCode,
  RuntimeState,
  RuntimeUpdateResult,
  ServerAction,
} from "../web/src/contracts/domains";

async function freshServer(page: Page, origin: string) {
  await login(page);
  const { csrf_token } = await readAuthenticatedSession(
    await page.request.get("/api/v1/auth/session"),
  );
  const headers = { "X-CSRF-Token": csrf_token, Origin: origin };
  const imported = await page.request.post("/api/v1/embers", {
    headers,
    data: {
      definition: JSON.stringify({
        schema: 1,
        name: "Empty installation",
        description: "",
        images: { Alpine: "alpine:3.22", Next: "alpine:3.23" },
        startup: "sleep 3600",
        work_dir: "/home/container",
        installer: { image: "alpine:3.22", entrypoint: "sh", script: "exit 0" },
        user: "1000:1000",
        variables: [],
      }),
    },
  });
  expect(imported.ok(), await imported.text()).toBeTruthy();
  const configuration = {
    name: "Fresh installation",
    description: "",
    spark_id: "mock-europe",
    ember_id: (await imported.json()).id,
    image: "alpine:3.22",
    variables: {},
    game_integration: true,
    cpu_limit: 0.5,
    memory_mb: 512,
    disk_mb: 0,
    ports: [],
  };
  const created = await page.request.post("/api/v1/servers", {
    headers,
    data: configuration,
  });
  expect(created.ok(), await created.text()).toBeTruthy();
  const { id }: { id: string } = await created.json();
  const endpoint = `/api/v1/servers/${id}`;
  const action = (action: ServerAction) =>
    page.request.post(`${endpoint}/actions`, { headers, data: { action } });
  return { id, endpoint, headers, action, configuration };
}

async function holdNextInstall(page: Page, id: string) {
  const armed = await page.request.post("/__test/hold-next-install", {
    params: { server_id: id },
    headers: { "X-Campfire-E2E": "hold-next-install" },
  });
  expect(armed.status()).toBe(204);
}

async function expectInstallerPaused(page: Page) {
  const output = page.getByRole("region", {
    name: "Console output",
    exact: true,
  });
  await expect(output.locator(".xterm-rows")).toContainText(
    "Installation paused.",
  );
}

test("a fresh server can cancel and retry installation and remains stopped until started", async ({
  page,
  baseURL,
}) => {
  const { id, endpoint, action } = await freshServer(page, baseURL!);
  const route = `/#servers/${id}`;
  const status = () => runtimeStatus(page, id);
  const clickAction = async (name: string) => {
    const response = page.waitForResponse(`**${endpoint}/actions`);
    await page.getByRole("button", { name, exact: true }).click();
    return response;
  };
  const consoleStatus = page
    .locator(".server-terminal-toolbar")
    .getByRole("status");

  expect(await status()).toMatchObject({ state: RuntimeState.NotInstalled });
  const earlyStart = await action(ServerAction.Start);
  expect(earlyStart.status()).toBe(503);
  expect(await earlyStart.json()).toMatchObject({
    code: "server.delivery_unavailable",
  });
  await page.goto(`${route}/console`);
  await expect(
    page.getByRole("heading", { name: "Ready to install", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Start", exact: true }),
  ).toBeHidden();

  await holdNextInstall(page, id);
  const installing = await clickAction("Install");
  expect(installing.status()).toBe(202);
  expect(await installing.json()).toMatchObject({
    state: RuntimeState.Installing,
    busy: true,
    file_system_busy: true,
  });
  await expectInstallerPaused(page);
  const cancelled = await clickAction("Stop");
  expect(cancelled.status()).toBe(202);
  await expect.poll(status).toMatchObject({
    state: RuntimeState.NotInstalled,
    operation: ServerAction.Install,
    operation_state: OperationState.Interrupted,
    busy: false,
    file_system_busy: false,
  });
  await expect(consoleStatus).toHaveText("Stopped");

  await page.goto(`${route}/activity`);
  const installs = page
    .getByRole("region", { name: "Activity", exact: true })
    .getByRole("row")
    .filter({
      has: page.getByRole("button", { name: "Installation", exact: true }),
    });
  await expect(installs).toContainText("Interrupted");
  await page.goto(`${route}/console`);
  await page
    .getByRole("button", { name: "Retry installation", exact: true })
    .click();
  await expect.poll(status).toMatchObject({
    state: RuntimeState.Stopped,
    operation: ServerAction.Install,
    operation_state: OperationState.Succeeded,
    busy: false,
    file_system_busy: false,
  });
  await expect(consoleStatus).toHaveText("Stopped");
  await page.goto(`${route}/activity`);
  await expect(installs.filter({ hasText: "Interrupted" })).toHaveCount(1);
  await expect(installs.filter({ hasText: "Succeeded" })).toHaveCount(1);

  await page.goto(`${route}/files`);
  await expect(
    page.getByText("This folder is empty.", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Start", exact: true }).click();
  await expect.poll(status).toMatchObject({ state: RuntimeState.Running });
  const events = await page.request.get(`${endpoint}/events`);
  expect(events.ok()).toBeTruthy();
  expect(await events.json()).toMatchObject({ items: [] });
  const monitoring = await page.request.get("/api/v1/monitoring");
  expect(monitoring.ok()).toBeTruthy();
  const { servers } = (await monitoring.json()) as MonitoringSnapshot;
  const monitored = servers.find((server) => server.id === id);
  expect(monitored).toBeDefined();
  expect(monitored?.game?.state).toBeUndefined();
});

test("a fresh server transfers to another Spark after its installer is killed", async ({
  page,
  baseURL,
}) => {
  const { id, endpoint, headers, action } = await freshServer(page, baseURL!);
  await holdNextInstall(page, id);
  expect((await action(ServerAction.Install)).status()).toBe(202);
  await page.goto(`/#servers/${id}/console`);
  await expectInstallerPaused(page);
  const killed = await action(ServerAction.Kill);
  expect(killed.status()).toBe(202);
  await expect
    .poll(() => runtimeStatus(page, id))
    .toMatchObject({
      state: RuntimeState.NotInstalled,
      operation: ServerAction.Install,
      operation_state: OperationState.Interrupted,
    });

  const transfer = await page.request.post(`${endpoint}/transfers`, {
    headers,
    data: { target_spark_id: "mock-america", ports: [] },
  });
  expect(transfer.status(), await transfer.text()).toBe(202);
  const job = (await transfer.json()) as ServerJob;
  expect(job).toMatchObject({
    type: JobType.Transfer,
    source_server_id: id,
    source_spark_id: "mock-europe",
    target_spark_id: "mock-america",
  });
  const activity = await openServerJob(page, id, job.id);
  await expect(activity.getByText("Complete", { exact: true })).toBeVisible({
    timeout: 20_000,
  });
  expect(await (await page.request.get(endpoint)).json()).toMatchObject({
    id,
    spark_id: "mock-america",
  });
  expect((await runtimeStatus(page, id)).state).toBe(RuntimeState.NotInstalled);
});

test("first installation starts from an empty state and keeps failed installer output accessible", async ({
  page,
}) => {
  await login(page);
  const initial = {
    server_id: "survival",
    state: RuntimeState.NotInstalled,
    ready: false,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
  };
  let status: Record<string, unknown> = initial;
  await mockServerStatus(page, "survival", () => status);
  let release = () => {};
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  let attempts = 0;
  await page.route("**/api/v1/servers/survival/actions", async (route) => {
    expect(route.request().postDataJSON()).toMatchObject({
      action: ServerAction.Install,
    });
    attempts++;
    if (attempts === 1) {
      status = {
        ...initial,
        state: RuntimeState.Installing,
        busy: true,
        file_system_busy: true,
        operation: ServerAction.Install,
        operation_state: OperationState.Running,
      };
      await pending;
      status = {
        ...initial,
        operation: ServerAction.Install,
        operation_state: OperationState.Failed,
        error_code: RuntimeErrorCode.InstallerFailed,
        error: "Installer script failed.",
      };
    } else {
      status = {
        ...initial,
        state: RuntimeState.Stopped,
        operation: ServerAction.Install,
        operation_state: OperationState.Succeeded,
      };
    }
    await route.fulfill({ status: 202, json: status });
  });

  await page.goto("/#servers/survival/files");
  await expect(
    page.getByRole("heading", { name: "Ready to install", exact: true }),
  ).toBeVisible();
  const tabs = page.getByRole("navigation", {
    name: "Server operations",
    exact: true,
  });
  const consoleOutput = page.getByRole("region", {
    name: "Console output",
    exact: true,
  });
  await expect(tabs).toBeHidden();
  await expect(consoleOutput).toBeHidden();
  const sparkUpdate = page.getByText("Spark update available", { exact: true });
  await expect(sparkUpdate).toBeVisible();
  await page.goto("/#servers/survival/backups");
  await expect(tabs).toBeVisible();
  await expect(sparkUpdate).toBeVisible();
  await page.goto("/#servers/survival/files");
  await expect(tabs).toBeHidden();
  await expect(sparkUpdate).toBeVisible();
  await screenshot(page, "server-install-empty.png");
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "server-install-empty-mobile.png");
  await page.setViewportSize({ width: 1400, height: 900 });
  try {
    await page.getByRole("button", { name: "Install", exact: true }).click();
    await expect(page).toHaveURL(/#servers\/survival\/console$/);
    await expect(tabs).toBeVisible();
    await expect(consoleOutput).toBeVisible();
    await expect(
      page.getByRole("heading", { name: "Ready to install", exact: true }),
    ).toBeHidden();
  } finally {
    release();
  }
  const retry = page.getByRole("button", {
    name: "Retry installation",
    exact: true,
  });
  await expect(retry).toBeEnabled();
  await expect(
    page.getByText("Installation failed.", { exact: true }),
  ).toBeVisible();
  await page.reload();
  await expect(consoleOutput).toBeVisible();
  await expect(retry).toBeEnabled();
  await retry.click();
  await expect(retry).toBeHidden();
  await expect(consoleOutput).toBeVisible();
  expect(attempts).toBe(2);
});

for (const state of [RuntimeState.Running, RuntimeState.Stopped]) {
  test(`runtime image updates preserve the ${state} state and report unchanged pulls`, async ({
    page,
    baseURL,
  }) => {
    const { id, endpoint, action } = await freshServer(page, baseURL!);
    const status = () => runtimeStatus(page, id);
    expect((await action(ServerAction.Install)).status()).toBe(202);
    await expect.poll(status).toMatchObject({
      state: RuntimeState.Stopped,
      busy: false,
      can_update_runtime: true,
    });
    expect((await action(ServerAction.Start)).status()).toBe(202);
    await expect.poll(status).toMatchObject({
      state: RuntimeState.Running,
      busy: false,
    });
    await page.goto(`/#servers/${id}/console`);
    await page
      .getByRole("combobox", { name: "Command", exact: true })
      .fill("mock-runtime outdated");
    await page.getByRole("button", { name: "Send command" }).click();
    await expect(
      page.getByRole("region", { name: "Console output" }),
    ).toContainText("Runtime image update available.");
    const notice = page.getByText("Runtime image update available", {
      exact: true,
    });
    await expandServerUpdates(page);
    await expect(notice).toBeVisible();
    if (state === RuntimeState.Stopped) {
      await page.getByRole("button", { name: "Stop", exact: true }).click();
      await expect(
        page.getByRole("button", { name: "Start", exact: true }),
      ).toBeEnabled();
    }
    await expect(notice).toBeVisible();
    if (state === RuntimeState.Running) {
      for (const route of ["servers", "dashboard"]) {
        await page.goto(`/#${route}`);
        const row = page
          .getByRole("row")
          .filter({ hasText: "Fresh installation" });
        await expect(
          row.getByText("Runtime image update available", { exact: true }),
        ).toBeVisible();
      }
      await page.goto(`/#servers/${id}/console`);
      await expandServerUpdates(page);
      await expect(notice).toBeVisible();
    }
    const name = "Update runtime image";
    const dialog = page.getByRole("dialog");
    const { deployment_revision } = await (
      await page.request.get(endpoint)
    ).json();
    expect(deployment_revision).toMatch(/\S/);
    for (const result of [
      RuntimeUpdateResult.Updated,
      RuntimeUpdateResult.Unchanged,
    ]) {
      await page.getByRole("button", { name: "More server actions" }).click();
      await page.getByRole("menuitem", { name }).click();
      await expect(dialog).toContainText("alpine:3.22");
      await expect(dialog).toContainText("Game files will not be reinstalled");
      await expect(dialog).toContainText(
        state === RuntimeState.Running
          ? "restart only if the image changes"
          : "server will remain stopped",
      );
      const accepted = page.waitForResponse(`**${endpoint}/actions`);
      await dialog.getByRole("button", { name, exact: true }).click();
      const response = await accepted;
      expect(response.request().postDataJSON()).toEqual({
        action: "update_runtime",
        expected_deployment_revision: deployment_revision,
      });
      expect(response.status()).toBe(202);
      await expect(dialog).toBeHidden();
      await expect(
        page.getByText(
          result === RuntimeUpdateResult.Updated
            ? "Runtime image updated."
            : "Already up to date.",
          { exact: true },
        ),
      ).toBeVisible();
      expect(await status()).toMatchObject({
        state,
        busy: false,
        operation: ServerAction.UpdateRuntime,
        operation_state: OperationState.Succeeded,
        runtime_update_result: result,
      });
      await expect(notice).toBeHidden();
    }
  });
}

test("combined server updates keep distinct confirmations and respect server grants", async ({
  page,
}) => {
  await login(page);
  let readOnly = false;
  await page.route("**/api/v1/servers/survival", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: {
        ...(await response.json()),
        deployment_sync_required: true,
        ...(readOnly
          ? {
              permissions: [
                Permission.ServerView,
                Permission.ServerConsoleRead,
              ],
            }
          : {}),
      },
    });
  });
  await mockServerStatus(page, "survival", () => ({
    server_id: "survival",
    state: RuntimeState.Running,
    ready: true,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
    steamcmd: true,
    can_update_runtime: true,
    game_update_available: true,
    runtime_update_available: true,
  }));
  await page.goto("/#servers/survival/console");
  const panel = page.getByRole("group", {
    name: "Updates and pending changes",
  });
  const summary = panel.locator("summary");
  await expect(summary).toContainText("4");
  await expect(panel.getByText("Game update available")).toBeHidden();
  await expect(page.locator(".xterm-rows")).toContainText("Saved the game");
  await screenshot(page, "server-updates-collapsed.png", panel);
  await summary.click();
  await expect(panel.getByRole("listitem")).toHaveCount(4);
  await expect(panel.getByRole("link", { name: "View Spark" })).toHaveAttribute(
    "href",
    /^#sparks\//,
  );
  await expect(
    panel.getByRole("button", { name: "Sync deployment" }),
  ).toBeEnabled();
  await screenshot(page, "server-updates.png");
  await summary.click();
  await expect(panel.getByText("Game update available")).toBeHidden();
  await summary.press("Enter");
  for (const [name, description] of [
    ["Update game files", "SteamCMD"],
    ["Update runtime image", "Game files will not be reinstalled"],
  ] as const) {
    await panel.getByRole("button", { name }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText(description);
    await dialog.getByRole("button", { name: "Cancel" }).click();
  }
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "server-updates-mobile.png", panel);
  readOnly = true;
  await page.reload();
  await expect(summary).toContainText("4");
  await expect(panel.getByText("Game update available")).toBeHidden();
  await summary.click();
  await expect(panel.getByRole("listitem")).toHaveCount(4);
  await expect(panel.getByRole("button")).toHaveCount(0);

  await page.setViewportSize({ width: 1400, height: 900 });
  for (const route of ["servers", "dashboard"]) {
    await page.goto(`/#${route}`);
    const row = page.getByRole("row").filter({ hasText: "Survival" });
    await row.getByText("2 pending changes").click();
    await expect(row.getByText("Game update available")).toBeVisible();
    await expect(row.getByText("Runtime image update available")).toBeVisible();
  }
});

test("Ember review blocks game updates even with an open confirmation", async ({
  page,
}) => {
  await page.clock.install();
  await login(page);
  let review = false;
  await page.route("**/api/v1/servers/survival", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), ember_review_required: review },
    });
  });
  await mockServerStatus(page, "survival", () => ({
    server_id: "survival",
    state: RuntimeState.Running,
    ready: true,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
    steamcmd: true,
    game_update_available: true,
  }));
  await page.goto("/#servers/survival/console");
  const count = page
    .getByRole("status")
    .filter({ hasText: "Updates and pending changes" });
  await expect(count).toHaveText("Updates and pending changes: 2");
  await expect(count).toHaveAttribute("aria-live", "polite");
  await expandServerUpdates(page);
  const name = "Update game files";
  const panel = page.getByRole("group", {
    name: "Updates and pending changes",
  });
  const update = panel.getByRole("button", { name });
  await update.click();
  const dialog = page.getByRole("dialog");
  const confirm = dialog.getByRole("button", { name, exact: true });
  await expect(confirm).toBeEnabled();
  review = true;
  await page.clock.fastForward(11000);
  await expect(confirm).toBeDisabled();
  const reason =
    "Review and apply the Ember update before updating the game files.";
  await expect(dialog.getByRole("alert")).toHaveText(reason);
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(count).toHaveText("Updates and pending changes: 3");
  await expect(update).toBeDisabled();
  await expect(panel.getByText(reason)).toBeVisible();
  await page.getByRole("button", { name: "More server actions" }).click();
  await expect(page.getByRole("menuitem", { name })).toBeDisabled();
  await page.keyboard.press("Escape");
  await panel.locator("summary").click();
  review = false;
  await page.clock.fastForward(11000);
  await expect(count).toHaveText("Updates and pending changes: 2");
  await expect(panel.getByText("Game update available")).toBeHidden();
  await expandServerUpdates(page);
  await expect(update).toBeEnabled();
});

test("a rejected retry only hides the failure it supersedes", async ({
  page,
}) => {
  await login(page);
  let status: RuntimeStatus = {
    server_id: "survival",
    state: RuntimeState.Running,
    ready: true,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
    operation: ServerAction.Restart,
    operation_id: "previous-restart",
    operation_state: OperationState.Failed,
    error: "Previous restart failed",
  };
  await mockServerStatus(page, "survival", () => ({ ...status }));
  await page.route("**/api/v1/servers/survival/actions", (route) =>
    route.fulfill({ status: 409, json: { error: "Retry rejected" } }),
  );
  await page.goto("/#servers/survival/console");
  const previous = page
    .getByRole("alert")
    .filter({ hasText: "Previous restart failed" });
  await expect(previous).toBeVisible();
  await page.getByRole("button", { name: "Restart", exact: true }).click();
  const rejected = page
    .getByRole("alert")
    .filter({ hasText: "Retry rejected" });
  await expect(rejected).toBeVisible();
  await expect(previous).toHaveCount(0);
  status = {
    ...status,
    operation_id: "scheduled-restart",
    error: "Scheduled restart failed",
  };
  const scheduled = page
    .getByRole("alert")
    .filter({ hasText: "Scheduled restart failed" });
  await expect(scheduled).toBeVisible();
  await expect(rejected).toBeVisible();
  await rejected
    .getByRole("button", { name: "Dismiss operation message" })
    .click();
  await expect(scheduled).toBeVisible();
});

test("panel actions report rejected restarts and asynchronous game failures across tabs", async ({
  page,
}) => {
  await login(page);
  let status: RuntimeStatus = {
    server_id: "survival",
    state: RuntimeState.Running,
    ready: true,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
    steamcmd: true,
    game_update_available: true,
    restart_required: true,
  };
  await mockServerStatus(page, "survival", () => ({ ...status }));
  await page.route("**/api/v1/servers/survival/status", (route) =>
    route.fulfill({ json: status }),
  );
  await page.route("**/api/v1/servers/survival/actions", async (route) => {
    const { action } = route.request().postDataJSON();
    if (action === ServerAction.Restart)
      return route.fulfill({
        status: 409,
        json: { error: "Restart rejected" },
      });
    expect(action).toBe(ServerAction.Update);
    status = {
      ...status,
      game_update_available: false,
      restart_required: false,
      busy: true,
      operation: ServerAction.Update,
      operation_id: "game-update",
      operation_state: OperationState.Running,
    };
    await route.fulfill({ status: 202, json: status });
  });
  await page.goto("/#servers/survival/files");
  await expandServerUpdates(page);
  const panel = page.getByRole("group", {
    name: "Updates and pending changes",
  });
  await panel.getByRole("button", { name: "Restart server" }).click();
  const rejected = page
    .getByRole("alert")
    .filter({ hasText: "Server restart failed." });
  await expect(rejected).toContainText("Restart rejected.");
  const dismiss = page.getByRole("button", {
    name: "Dismiss operation message",
  });
  await dismiss.click();
  await expect(rejected).toBeHidden();
  const name = "Update game files";
  await panel.getByRole("button", { name }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name, exact: true })
    .click();
  const progress = page.getByText("Game file update in progress.");
  await expect(progress).toBeVisible();
  await expect(dismiss).toHaveCount(0);
  const tabs = page.getByRole("navigation", { name: "Server operations" });
  await tabs.getByRole("link", { name: "Backups" }).click();
  await expect(
    page.getByRole("table", { name: "Server backups" }),
  ).toBeVisible();
  await expect(progress).toBeVisible();
  status = {
    ...status,
    busy: false,
    operation_state: OperationState.Failed,
    error: "Steam download failed",
  };
  const failure = page
    .getByRole("alert")
    .filter({ hasText: "Game file update failed." });
  await expect(failure).toContainText("Steam download failed.");
  await expect(progress).toBeHidden();
  await expect(page.getByText(/Steam download failed/)).toHaveCount(1);
  const banner = await failure.boundingBox();
  expect(banner!.y + banner!.height).toBeLessThanOrEqual(
    (await page.locator(".operations-resources").boundingBox())!.y,
  );
  await tabs.getByRole("link", { name: "Activity" }).click();
  await expect(failure).toBeVisible();
  await dismiss.click();
  await expect(failure).toBeHidden();
  const poll = page.waitForResponse("**/api/v1/servers/status");
  await tabs.getByRole("link", { name: "Backups" }).click();
  await expect(
    page.getByRole("table", { name: "Server backups" }),
  ).toBeVisible();
  await poll;
  await expect(page.getByText(/Steam download failed/)).toHaveCount(0);
  await tabs.getByRole("link", { name: "Console" }).click();
  await expect(failure).toBeHidden();
  status = { ...status, operation_id: "another-update" };
  await expect(failure).toBeVisible();
  await tabs.getByRole("link", { name: "Activity" }).click();
  await expect(failure).toBeVisible();
});

test("runtime confirmation warns about pending changes and rechecks eligibility", async ({
  page,
}) => {
  await login(page);
  let eligible = true;
  await mockServerStatus(page, "survival", () => ({
    server_id: "survival",
    state: RuntimeState.Running,
    ready: true,
    busy: false,
    file_system_busy: false,
    can_update_runtime: eligible,
    restart_required: true,
    disk_quota_enforced: false,
  }));
  await page.goto("/#servers/survival/console");
  const name = "Update runtime image";
  await page.getByRole("button", { name: "More server actions" }).click();
  await page.getByRole("menuitem", { name }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("apply pending configuration changes");
  const confirm = dialog.getByRole("button", { name, exact: true });
  await expect(confirm).toBeEnabled();
  eligible = false;
  await expect(confirm).toBeDisabled();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toBeHidden();
});

test("runtime confirmation requires a new review for saved settings and image changes", async ({
  page,
  baseURL,
}) => {
  await page.clock.install();
  const { id, endpoint, headers, action, configuration } = await freshServer(
    page,
    baseURL!,
  );
  expect((await action(ServerAction.Install)).status()).toBe(202);
  await expect
    .poll(() => runtimeStatus(page, id))
    .toMatchObject({
      state: RuntimeState.Stopped,
      busy: false,
      can_update_runtime: true,
    });
  await page.goto(`/#servers/${id}/console`);
  const name = "Update runtime image";
  await page.getByRole("button", { name: "More server actions" }).click();
  await page.getByRole("menuitem", { name }).click();
  const dialog = page.getByRole("dialog");
  const confirm = dialog.getByRole("button", { name, exact: true });
  const review = dialog.getByRole("button", {
    name: "Review latest deployment",
  });
  await expect(confirm).toBeEnabled();
  await expect(dialog).toContainText(configuration.image);

  async function save(image: string) {
    const response = await page.request.put(endpoint, {
      headers,
      data: { ...configuration, image, memory_mb: 768 },
    });
    expect(response.ok(), await response.text()).toBeTruthy();
    const { deployment_revision } = await (
      await page.request.get(endpoint)
    ).json();
    expect(deployment_revision).toMatch(/\S/);
    return deployment_revision;
  }

  const settingsRevision = await save(configuration.image);
  await page.clock.fastForward(11000);
  await expect(dialog.getByRole("alert")).toContainText(
    "saved server settings changed",
  );
  await expect(confirm).toBeDisabled();
  await review.click();
  await expect(confirm).toBeEnabled();

  // Change the image between the last metadata read and the action request.
  const imageRevision = await save("alpine:3.23");
  const conflict = page.waitForResponse(`**${endpoint}/actions`);
  await confirm.click();
  const rejected = await conflict;
  expect(rejected.request().postDataJSON()).toEqual({
    action: ServerAction.UpdateRuntime,
    expected_deployment_revision: settingsRevision,
  });
  expect(rejected.status()).toBe(409);
  await expect(dialog.getByRole("alert")).toContainText(/review/i);
  await expect(confirm).toBeDisabled();
  await expect(review).toBeEnabled();
  await expect(dialog).toContainText(configuration.image);
  await expect(dialog).not.toContainText("alpine:3.23");
  await review.click();
  await expect(dialog).toContainText("alpine:3.23");
  const accepted = page.waitForResponse(`**${endpoint}/actions`);
  await confirm.click();
  const response = await accepted;
  expect(response.request().postDataJSON()).toEqual({
    action: ServerAction.UpdateRuntime,
    expected_deployment_revision: imageRevision,
  });
  expect(response.status()).toBe(202);
  await expect(dialog).toBeHidden();
});

test("runtime recovery pending allows a manual stop but not a restart", async ({
  page,
}) => {
  await login(page);
  await mockServerStatus(page, "survival", () => ({
    server_id: "survival",
    state: RuntimeState.Paused,
    ready: false,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
    operation: ServerAction.UpdateRuntime,
    operation_state: OperationState.Failed,
    runtime_recovery_pending: true,
  }));
  await page.goto("/#servers/survival/console");
  await expect(page.getByText("Runtime image recovery pending.")).toBeVisible();
  await expect(page.getByText(/restart Spark to retry recovery/)).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Start", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByRole("button", { name: "Restart", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByRole("button", { name: "Stop", exact: true }),
  ).toBeEnabled();
  await page.getByRole("button", { name: "More server actions" }).click();
  await expect(page.getByRole("menuitem", { name: "Kill" })).toBeEnabled();
});

for (const operation of [ServerAction.Stop, ServerAction.Kill]) {
  test(`runtime recovery instructions remain on all tabs after a failed ${operation}`, async ({
    page,
  }) => {
    await login(page);
    let state: RuntimeState = RuntimeState.Paused;
    await mockServerStatus(page, "survival", () => ({
      server_id: "survival",
      state,
      ready: false,
      busy: false,
      file_system_busy: false,
      disk_quota_enforced: false,
      operation,
      operation_state: OperationState.Failed,
      runtime_recovery_pending: state === RuntimeState.Paused,
    }));
    await page.goto("/#servers/survival/console");
    const tabs = page.getByRole("navigation", { name: "Server operations" });
    for (const name of ["Console", "Files", "Backups", "Activity"]) {
      const tab = tabs.getByRole("link", { name, exact: true });
      await tab.click();
      await expect(tab).toHaveAttribute("aria-current", "page");
      await expect(
        page.getByText(/restart Spark to retry recovery/),
      ).toBeVisible();
      await expect(
        page.getByRole("button", { name: "Dismiss operation message" }),
      ).toHaveCount(0);
    }
    state = RuntimeState.Unknown;
    const badge = page.locator(".page-header .server-state");
    await expect(badge).toContainText("Unavailable");
    await expect(
      page.getByText(/restart Spark to retry recovery/),
    ).toBeVisible();
    state = RuntimeState.Stopped;
    await expect(badge).toContainText("Stopped");
    await expect(
      page.getByText(/restart Spark to retry recovery/),
    ).toBeHidden();
  });
}

test("SteamCMD updates require confirmation and can retry a failed download", async ({
  page,
}) => {
  await login(page);
  let status = {
    server_id: "survival",
    steamcmd: true,
    state: RuntimeState.Running,
    ready: true,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
    operation: ServerAction.Start,
    operation_state: OperationState.Succeeded,
  };
  await mockServerStatus(page, "survival", () => status);
  let attempts = 0;
  await page.route("**/api/v1/servers/survival/actions", async (route) => {
    expect(route.request().postDataJSON()).toEqual({ action: "update" });
    attempts++;
    status = {
      ...status,
      state: attempts === 1 ? RuntimeState.NotInstalled : RuntimeState.Stopped,
      ready: false,
      operation: ServerAction.Update,
      operation_state:
        attempts === 1 ? OperationState.Failed : OperationState.Succeeded,
    };
    await route.fulfill({ status: 202, json: status });
  });
  await page.goto("/#servers/survival/console");
  await page
    .getByRole("button", { name: "More server actions", exact: true })
    .click();
  await page.getByRole("menuitem", { name: "Update game files" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("server will remain stopped");
  expect(attempts).toBe(0);
  await dialog
    .getByRole("button", { name: "Update game files", exact: true })
    .click();
  await page.getByRole("button", { name: "Retry update", exact: true }).click();
  await dialog
    .getByRole("button", { name: "Update game files", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Start", exact: true }),
  ).toBeEnabled();
  expect(attempts).toBe(2);
});

test("view-only users can read Activity before installation without an install action", async ({
  page,
}) => {
  await login(page);
  await mockServerStatus(page, "survival", () => ({
    server_id: "survival",
    state: RuntimeState.NotInstalled,
    ready: false,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
  }));
  await page.route("**/api/v1/servers/survival", async (route) => {
    const response = await route.fetch();
    const server = await response.json();
    await route.fulfill({
      response,
      json: { ...server, permissions: ["server.view"] },
    });
  });
  await page.goto("/#servers/survival/console");
  await expect(
    page.getByRole("heading", { name: "Activity", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("region", { name: "Activity", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Install", exact: true }),
  ).toBeHidden();
  await page.goto("/#servers/survival/backups");
  await expect(
    page.getByRole("region", { name: "Activity", exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("table", { name: "Server backups" })).toHaveCount(
    0,
  );
});
