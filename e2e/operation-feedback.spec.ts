import type { Page } from "@playwright/test";
import { test, expect, runtimeStatus, seedServerIDs } from "./fixtures";
import { login, mockServerStatus } from "./screens";
import {
  BackupMode,
  OperationState,
  RuntimeState,
  ServerAction,
} from "../web/src/contracts/domains";

import type { RuntimeStatus } from "../web/src/api/runtime";
import { readAuthenticatedSession } from "./auth";

async function completeAction(
  page: Page,
  action: ServerAction,
  backup?: string,
) {
  const session = await readAuthenticatedSession(
    await page.request.get("/api/v1/auth/session"),
  );
  const response = await page.request.post(
    `/api/v1/servers/${seedServerIDs.survival}/actions`,
    {
      data: {
        action,
        backup,
        backup_mode:
          action === ServerAction.Backup ? BackupMode.Full : undefined,
      },
      headers: {
        "X-CSRF-Token": session.csrf_token,
        Origin: "http://127.0.0.1:8099",
      },
    },
  );
  expect(response.ok(), await response.text()).toBeTruthy();
  const result = (await response.json()) as RuntimeStatus;
  if (!result.operation_id)
    throw new Error("Action did not return an operation ID");
  await expect
    .poll(async () => {
      const status = await runtimeStatus(page, seedServerIDs.survival);
      return { id: status.operation_id, state: status.operation_state };
    })
    .toEqual({ id: result.operation_id, state: OperationState.Succeeded });
  return result.operation_id;
}

for (const action of [ServerAction.Backup, ServerAction.Restore]) {
  test(`${action} confirmations respect operation scope and page session`, async ({
    page,
  }) => {
    await login(page);
    await page.clock.install();
    const backupID = await completeAction(page, ServerAction.Backup);
    const archive = `full-${backupID}.tar.gz`;
    if (action === ServerAction.Restore) {
      await completeAction(page, ServerAction.Stop);
      await completeAction(page, action, archive);
    }
    await page.goto("/#servers/survival/backups");
    const backups = page.getByRole("table", {
      name: "Server backups",
      exact: true,
    });
    await expect(
      backups.getByRole("row").filter({ hasText: archive }),
    ).toBeVisible();
    const message = page.getByText(
      action === ServerAction.Backup
        ? "Backup created."
        : "Backup restored. The server is stopped.",
      { exact: true },
    );
    await expect(message).toHaveCount(0);
    if (action === ServerAction.Backup) {
      await page
        .getByRole("button", { name: "Create backup", exact: true })
        .click();
      await page
        .getByRole("menuitem", { name: "Full backup", exact: true })
        .click();
    } else {
      await page
        .getByRole("row")
        .filter({ hasText: archive })
        .getByRole("button", { name: "Restore", exact: true })
        .click();
      await page
        .getByRole("dialog", {
          name: "Restore backup for Survival?",
          exact: true,
        })
        .getByRole("button", { name: "Restore", exact: true })
        .click();
    }
    await expect(message).toBeVisible();
    if (action === ServerAction.Backup) {
      await page.clock.fastForward(3000);
      await expect(message).toBeVisible();
      await page.clock.fastForward(2100);
      await expect(message).toBeHidden({ timeout: 1000 });
    }
    const tabs = page.getByRole("navigation", {
      name: "Server operations",
      exact: true,
    });
    await tabs.getByRole("link", { name: "Console", exact: true }).click();
    await expect(
      page.getByRole("region", { name: "Console output", exact: true }),
    ).toBeVisible();
    if (action === ServerAction.Restore) await expect(message).toBeVisible();
    else await expect(message).toHaveCount(0);
    await tabs.getByRole("link", { name: "Backups", exact: true }).click();
    await expect(backups).toBeVisible();
    if (action === ServerAction.Backup) await expect(message).toHaveCount(0);
    await page.reload();
    await expect(backups).toBeVisible();
    await expect(message).toHaveCount(0);
  });
}

test("progress survives tab changes and success expires despite polling", async ({
  page,
}) => {
  await login(page);
  await page.clock.install();
  let status: RuntimeStatus = {
    server_id: seedServerIDs.survival,
    state: RuntimeState.Running,
    ready: true,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
  };
  await mockServerStatus(page, seedServerIDs.survival, () => ({ ...status }));
  await page.route("**/api/v1/servers/survival/actions", (route) => {
    expect(route.request().postDataJSON().action).toBe(ServerAction.Restart);
    status = {
      ...status,
      busy: true,
      operation: ServerAction.Restart,
      operation_id: "restart",
      operation_state: OperationState.Running,
    };
    return route.fulfill({ status: 202, json: status });
  });
  await page.goto("/#servers/survival/files");
  await page.getByRole("button", { name: "Restart", exact: true }).click();
  const progress = page.getByText("Server restart in progress.");
  await expect(progress).toBeVisible();
  await page.clock.fastForward(6000);
  await page
    .getByRole("navigation", { name: "Server operations" })
    .getByRole("link", { name: "Activity" })
    .click();
  await expect(progress).toBeVisible();
  status = {
    ...status,
    busy: false,
    operation_state: OperationState.Succeeded,
  };
  const success = page.getByText("Server restart completed.");
  await expect(success).toBeVisible();
  await expect(progress).toBeHidden();
  await page.clock.fastForward(3000);
  await expect(success).toBeVisible();
  await page.clock.fastForward(2100);
  await expect(success).toBeHidden({ timeout: 1000 });
  await page.clock.fastForward(6000);
  await expect(success).toBeHidden();
});

test("console lifecycle confirmations are limited to the current page session", async ({
  page,
}) => {
  await login(page);
  await completeAction(page, ServerAction.Stop);
  await page.goto("/#servers/survival/console");
  await expect(
    page.getByRole("button", { name: "Start", exact: true }),
  ).toBeEnabled();
  await expect(
    page.getByText("Server stop completed.", { exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "Start", exact: true }).click();
  const message = page.getByText("Server start completed.", { exact: true });
  await expect(message).toBeVisible();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("link", { name: "Servers", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Open Survival", exact: true })
    .click();
  await expect(page.getByText("Live", { exact: true })).toBeVisible();
  await expect(message).toHaveCount(0);
});
