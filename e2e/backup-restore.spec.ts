import {
  test,
  expect,
  screenshot,
  runtimeStatus,
  seedServerIDs,
} from "./fixtures";
import { loginWithApi } from "./auth";
import type { Role } from "../web/src/api/access";
import { login, openServerTab } from "./screens";

for (const access of ["read", "create", "restore"] as const) {
  test(`backup ${access} access only exposes authorized actions`, async ({
    page,
    request,
    baseURL,
  }) => {
    const { csrf_token } = await loginWithApi(request);
    const headers = { "X-CSRF-Token": csrf_token, Origin: baseURL! };
    const roleResponse = await request.post("/api/v1/roles", {
      headers,
      data: {
        name: `Backup ${access} access`,
        scope: "server",
        permissions: [
          "server.view",
          "server.backups.read",
          "server.backups.download",
          ...(access === "read" ? [] : [`server.backups.${access}`]),
        ],
      },
    });
    expect(roleResponse.ok()).toBeTruthy();
    const role = (await roleResponse.json()) as Role;
    expect(
      (
        await request.post(
          `/api/v1/servers/${seedServerIDs.survival}/members`,
          {
            headers,
            data: { username: "viewer", role_id: role.id },
          },
        )
      ).ok(),
    ).toBeTruthy();
    await loginWithApi(page.request, "viewer");
    await page.goto("/#servers/survival/backups");
    const table = page.getByRole("table", {
      name: "Server backups",
      exact: true,
    });
    await expect(table.locator("tbody tr")).toHaveCount(2);
    for (const name of ["Create backup", "Upload backup"]) {
      const action = page.getByRole("button", { name, exact: true });
      if (access === "create") await expect(action).toBeEnabled();
      else await expect(action).toHaveCount(0);
    }
    const restore = table.getByRole("button", { name: "Restore", exact: true });
    if (access === "restore") {
      await expect(restore).toHaveCount(2);
      await expect(restore.first()).toBeEnabled();
    } else await expect(restore).toHaveCount(0);
    await expect(table.getByRole("button", { name: /^Delete / })).toHaveCount(
      0,
    );
    await expect(table.getByRole("link", { name: /^Download / })).toHaveCount(
      2,
    );

    if (access === "restore") {
      await restore.first().click();
      const dialog = page.getByRole("dialog", {
        name: "Restore backup for Survival?",
        exact: true,
      });
      // Restore implies backup read, which grants the power controls.
      await expect(
        dialog.getByRole("button", {
          name: "Stop, restore and restart",
          exact: true,
        }),
      ).toBeEnabled();
      await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
      await expect(dialog).toHaveCount(0);
    }
  });
}

for (const restart of [true, false]) {
  test(`running-server restore confirms data loss and restarts ${restart}`, async ({
    page,
  }) => {
    await login(page);
    await openServerTab(page, "backups", "Backups");
    const actions: string[] = [];
    page.on("request", (request) => {
      if (
        request.url().endsWith("/servers/survival/actions") &&
        request.method() === "POST"
      )
        actions.push((request.postDataJSON() as { action: string }).action);
    });
    const row = page
      .getByRole("row")
      .filter({ hasText: "mock-nightly.tar.gz" });
    await row.getByRole("button", { name: "Restore", exact: true }).click();
    const dialog = page.getByRole("dialog", {
      name: "Restore backup for Survival?",
      exact: true,
    });
    await expect(dialog).toContainText(
      "Changes made since this backup will be lost",
    );
    await expect(dialog).toContainText(
      "Connected players will be disconnected",
    );
    const checkbox = dialog.getByRole("checkbox", {
      name: "Restart server after restoring",
      exact: true,
    });
    await expect(checkbox).toBeChecked();
    if (restart) {
      await screenshot(page, "restore-running-confirm.png", dialog);
      await page.setViewportSize({ width: 320, height: 844 });
    } else await checkbox.uncheck();
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
    expect(actions).toEqual([]);
    await row.getByRole("button", { name: "Restore", exact: true }).click();
    if (!restart) await checkbox.uncheck();
    let releaseRestore = () => {};
    if (restart) {
      const allowed = new Promise<void>((resolve) => {
        releaseRestore = resolve;
      });
      await page.route("**/api/v1/servers/survival/actions", async (route) => {
        if (
          (route.request().postDataJSON() as { action: string }).action ===
          "restore"
        )
          await allowed;
        await route.continue();
      });
    }
    await dialog
      .getByRole("button", {
        name: restart ? "Stop, restore and restart" : "Stop and restore",
        exact: true,
      })
      .click();
    if (restart) {
      try {
        await expect(
          dialog.getByText("Restoring backup…", { exact: true }),
        ).toBeVisible();
        await expect(
          dialog.getByRole("button", { name: "Cancel", exact: true }),
        ).toBeDisabled();
        await page.keyboard.press("Escape");
        await expect(dialog).toBeVisible();
      } finally {
        releaseRestore();
      }
    }
    await expect(dialog).toHaveCount(0);
    expect(actions).toEqual(
      restart ? ["stop", "restore", "start"] : ["stop", "restore"],
    );
    await expect(
      page.getByText(
        restart
          ? "Backup restored. The server is running."
          : "Backup restored. The server is stopped.",
        { exact: true },
      ),
    ).toBeVisible();
  });
}

test("a stopped-server restore confirms the replacement and remains stopped", async ({
  page,
}) => {
  await login(page);
  await page.goto("/#servers/creative/backups");
  const row = page.getByRole("row").filter({ hasText: "mock-nightly.tar.gz" });
  await row.getByRole("button", { name: "Restore", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: "Restore backup for Creative?",
    exact: true,
  });
  await expect(dialog).toContainText("The server will remain stopped");
  await expect(dialog.getByRole("checkbox")).toHaveCount(0);
  await expect(dialog).toContainText(
    "This replaces all current game files with this backup.",
  );
  await expect(dialog).toContainText("mock-nightly.tar.gz");
  await page.setViewportSize({ width: 390, height: 844 });
  await dialog.getByRole("button", { name: "Restore", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(
    page.getByText("Backup restored. The server is stopped.", { exact: true }),
  ).toBeVisible();
});

test("a failed restore leaves the stopped server off and reports the error", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "backups", "Backups");
  const actions: string[] = [];
  await page.route("**/api/v1/servers/survival/actions", async (route) => {
    const input = route.request().postDataJSON() as { action: string };
    actions.push(input.action);
    const response = await route.fetch();
    if (input.action !== "restore") return route.fulfill({ response });
    const status = await response.json();
    await route.fulfill({
      response,
      json: {
        ...status,
        busy: false,
        file_system_busy: false,
        state: "stopped",
        operation_state: "failed",
        error: "The backup archive could not be restored.",
      },
    });
  });
  await page
    .getByRole("row")
    .filter({ hasText: "mock-nightly.tar.gz" })
    .getByRole("button", { name: "Restore", exact: true })
    .click();
  const dialog = page.getByRole("dialog", {
    name: "Restore backup for Survival?",
    exact: true,
  });
  await dialog
    .getByRole("button", { name: "Stop, restore and restart", exact: true })
    .click();
  await expect(dialog).toHaveCount(0);
  const failure = page
    .getByRole("alert")
    .filter({ hasText: "Backup restoration failed." });
  await expect(failure).toContainText(
    "The backup archive could not be restored.",
  );
  expect(actions).toEqual(["stop", "restore"]);
  await expect(page.locator(".page-header .server-state")).toContainText(
    "Stopped",
  );
  expect(await runtimeStatus(page, seedServerIDs.survival)).toMatchObject({
    state: "stopped",
  });
  await page.getByRole("link", { name: "Files", exact: true }).click();
  await expect(failure).toBeVisible();
  await failure
    .getByRole("button", { name: "Dismiss operation message" })
    .click();
  await expect(failure).toHaveCount(0);
});
