import type { Page } from "@playwright/test";
import { test, expect, runtimeStatus, screenshot } from "./fixtures";
import { readAuthenticatedSession } from "./auth";
import type { MonitoringSnapshot } from "../web/src/api/monitoring";
import { login, mockServerStatus, openServerJob } from "./screens";
import type { ServerJob } from "../web/src/api/jobs";
import {
  JobType,
  OperationState,
  RuntimeErrorCode,
  RuntimeState,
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
        images: { Alpine: "alpine:3.22" },
        startup: "sleep 3600",
        work_dir: "/home/container",
        installer: { image: "alpine:3.22", entrypoint: "sh", script: "exit 0" },
        user: "1000:1000",
        variables: [],
      }),
    },
  });
  expect(imported.ok(), await imported.text()).toBeTruthy();
  const created = await page.request.post("/api/v1/servers", {
    headers,
    data: {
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
    },
  });
  expect(created.ok(), await created.text()).toBeTruthy();
  const { id }: { id: string } = await created.json();
  const endpoint = `/api/v1/servers/${id}`;
  const action = (action: ServerAction) =>
    page.request.post(`${endpoint}/actions`, { headers, data: { action } });
  return { id, endpoint, headers, action };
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
