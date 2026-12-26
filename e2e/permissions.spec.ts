import type { APIRequestContext, Page } from "@playwright/test";
import { test, expect, screenshot, seedServerIDs } from "./fixtures";
import { loginWithApi } from "./auth";
import { addServerMember, createServerRole, grantServerAccess } from "./roles";
import { Permission } from "../web/src/contracts/permissions";
import type { Role, ServerAccess } from "../web/src/api/access";
import type { PermissionDefinition } from "../web/src/api/permissions";
import {
  login,
  openFileActions,
  openScreen,
  openServerActions,
  waitForRootFolderSizes,
} from "./screens";

test("adding a collaborator preserves a concurrent downgrade", async ({
  page,
  request,
  baseURL,
}) => {
  await login(page);
  const { csrf_token } = await loginWithApi(request);
  const headers = { "X-CSRF-Token": csrf_token, Origin: baseURL! };
  const serverID = seedServerIDs.survival;
  const operator = await createServerRole(request, headers, {
    name: "Game operator",
    permissions: [Permission.ServerView, Permission.ServerOperate],
  });
  const reader = await createServerRole(request, headers, {
    name: "Game reader",
    permissions: [Permission.ServerView],
  });
  const grantID = await grantServerAccess(request, headers, {
    serverID,
    username: "alex",
    roleID: operator.id,
  });

  const drawer = page.getByRole("dialog", { name: "Edit server" });
  async function openAccess() {
    const menu = await openServerActions(page, "Survival");
    await menu.getByRole("menuitem", { name: "Edit server" }).click();
    await drawer.getByRole("button", { name: "Access", exact: true }).click();
    await expect(drawer.getByText("alex", { exact: true })).toBeVisible();
  }
  async function saveAccess() {
    await drawer.getByRole("button", { name: "Next: Review" }).click();
    await drawer.getByRole("button", { name: "Save changes" }).click();
    await expect(drawer).toHaveCount(0);
  }
  async function readGrants() {
    const response = await request.get(`/api/v1/servers/${serverID}/access`);
    return ((await response.json()) as ServerAccess).grants;
  }

  await openAccess();
  const downgrade = await request.put(
    `/api/v1/servers/${serverID}/access/grants/${grantID}`,
    { headers, data: { access_role_id: reader.id } },
  );
  await expect(downgrade).toBeOK();

  await drawer.getByRole("combobox", { name: "User", exact: true }).click();
  await page.getByRole("option", { name: "Sam Chen (sam)" }).click();
  await drawer.getByRole("button", { name: "Add access" }).click();
  await saveAccess();
  const grants = await readGrants();
  expect(grants.find((grant) => grant.username === "alex")).toMatchObject({
    access_role_id: reader.id,
  });
  expect(grants.some((grant) => grant.username === "sam")).toBe(true);

  // Only an explicit edit after reviewing the downgrade should restore access.
  await openAccess();
  await drawer.getByRole("combobox", { name: "User", exact: true }).click();
  await page.getByRole("option", { name: "Alex Rivera (alex)" }).click();
  await drawer.getByRole("combobox", { name: "Server access role" }).click();
  await page.getByRole("option", { name: operator.name, exact: true }).click();
  await drawer.getByRole("button", { name: "Add access" }).click();
  await drawer
    .locator(".access-member")
    .filter({ hasText: "sam" })
    .getByRole("button", { name: "Remove" })
    .click();
  await saveAccess();
  const updated = await readGrants();
  expect(updated.find((grant) => grant.username === "alex")).toMatchObject({
    id: Number(grantID),
    access_role_id: operator.id,
  });
  expect(updated.some((grant) => grant.username === "sam")).toBe(false);
});

test("server permission presets replace the selection with their complete grants", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "roles", "Roles");
  await page
    .getByRole("button", { name: "+ Create role", exact: true })
    .click();
  const drawer = page.getByRole("dialog", { name: "Create role", exact: true });
  const suggestedName = drawer.getByLabel("Name", { exact: true });
  await expect(suggestedName).toHaveValue("Server viewer");
  const preset = drawer.getByRole("combobox", {
    name: "Apply a permission preset",
    exact: true,
  });
  await preset.click();
  await expect(page.getByRole("option")).toHaveCount(5);
  expect((await page.getByRole("option").allTextContents()).sort()).toEqual(
    [
      "Choose a preset…",
      "Log viewer",
      "Basic operator",
      "Backup maintainer",
      "Server administrator",
    ].sort(),
  );
  await page.getByRole("option", { name: "Log viewer", exact: true }).click();
  await expect(suggestedName).toHaveValue("Log viewer");
  async function selectedPermissions() {
    return drawer
      .locator('input[type="checkbox"]:checked')
      .evaluateAll((boxes) =>
        boxes
          .map((box) => box.closest("li")!.getAttribute("data-permission")!)
          .sort(),
      );
  }
  expect(await selectedPermissions()).toEqual([
    "server.console.read",
    "server.view",
  ]);
  await preset.click();
  await page
    .getByRole("option", { name: "Basic operator", exact: true })
    .click();
  await expect(suggestedName).toHaveValue("Basic operator");
  expect(await selectedPermissions()).toEqual([
    "server.console.read",
    "server.operate",
    "server.view",
  ]);
  await preset.click();
  await page
    .getByRole("option", { name: "Backup maintainer", exact: true })
    .click();
  await expect(suggestedName).toHaveValue("Backup maintainer");
  expect(await selectedPermissions()).toEqual([
    "server.backups.create",
    "server.backups.download",
    "server.backups.read",
    "server.backups.restore",
    "server.console.read",
    "server.operate",
    "server.view",
  ]);
  await preset.click();
  await page
    .getByRole("option", { name: "Server administrator", exact: true })
    .click();
  await expect(suggestedName).toHaveValue("Server administrator");
  const catalogResponse = await page.request.get("/api/v1/permissions");
  expect(catalogResponse.ok()).toBeTruthy();
  const catalog = (await catalogResponse.json()) as PermissionDefinition[];
  const administratorPermissions = catalog
    .filter((item) => item.id !== "server.delete")
    .map((item) => item.id)
    .sort();
  expect(await selectedPermissions()).toEqual(administratorPermissions);
  await drawer
    .getByLabel("Name", { exact: true })
    .fill("Server administrators");
  await drawer.getByRole("button", { name: "Save role", exact: true }).click();
  await expect(drawer).toHaveCount(0);
  const response = await page.request.get("/api/v1/roles");
  const roles = (await response.json()) as Role[];
  const saved = roles.find((role) => role.name === "Server administrators");
  expect(saved?.scope).toBe("server");
  expect(saved?.permissions.slice().sort()).toEqual(administratorPermissions);
});

test("permission tree adds prerequisites and clears dependent grants without confirmation", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "roles", "Roles");
  await page
    .getByRole("button", { name: "+ Create role", exact: true })
    .click();
  const dialog = page.getByRole("dialog", { name: "Create role", exact: true });
  await dialog
    .getByLabel("Name", { exact: true })
    .fill("Backup restoration crew");
  await dialog
    .getByRole("combobox", { name: "Apply a permission preset", exact: true })
    .click();
  await page
    .getByRole("option", { name: "Backup maintainer", exact: true })
    .click();
  for (const name of ["Create, rename, and pin backups", "Download backups"]) {
    await dialog.getByRole("checkbox", { name, exact: true }).uncheck();
  }
  const restore = dialog.getByRole("checkbox", {
    name: "Restore backups",
    exact: true,
  });
  const write = dialog.getByRole("checkbox", {
    name: "Write files",
    exact: true,
  });
  const operate = dialog.getByRole("checkbox", {
    name: "Operate server",
    exact: true,
  });
  const confirmations: string[] = [];
  page.on("dialog", async (confirmation) => {
    confirmations.push(confirmation.message());
    await confirmation.accept();
  });
  const pluginActions = dialog.getByRole("checkbox", {
    name: "Run plugin actions",
    exact: true,
  });
  await expect(pluginActions).not.toBeChecked();
  const deleteServer = dialog.getByRole("checkbox", {
    name: "Delete server",
    exact: true,
  });
  await expect(deleteServer).not.toBeChecked();
  await expect(restore).toHaveAccessibleDescription(
    "Restore game files from a backup",
  );
  await expect(dialog.getByText(/Also requires:/)).toHaveCount(0);
  await expect(restore).toBeChecked();
  await expect(write).not.toBeChecked();
  const reinstall = dialog.getByRole("checkbox", {
    name: "Update or reinstall",
    exact: true,
  });
  const configure = dialog.getByRole("checkbox", {
    name: "Configure server",
    exact: true,
  });
  await reinstall.check();
  await expect(configure).not.toBeChecked();
  await configure.check();
  await configure.uncheck();
  await expect(reinstall).toBeChecked();
  await reinstall.uncheck();
  await expect(
    dialog.getByRole("checkbox", { name: "Operate server", exact: true }),
  ).toBeChecked();
  await expect(
    dialog.getByRole("checkbox", { name: "Delete files", exact: true }),
  ).not.toBeChecked();
  await screenshot(page, "role-permissions.png", dialog);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "role-permissions-mobile.png", dialog);
  await write.check();
  await write.uncheck();
  await expect(restore).toBeChecked();
  await pluginActions.check();
  await operate.uncheck();
  await expect(pluginActions).toBeChecked();
  await pluginActions.uncheck();
  await expect(restore).not.toBeChecked();
  for (const name of [
    "Configure server",
    "Update or reinstall",
    "Read files",
    "Write files",
    "View backups",
    "View schedules",
  ]) {
    await expect(
      dialog.getByRole("checkbox", { name, exact: true }),
    ).not.toBeChecked();
  }
  await operate.check();
  await expect(restore).not.toBeChecked();
  for (const name of ["View server", "Read console"]) {
    await expect(
      dialog.getByRole("checkbox", { name, exact: true }),
    ).toBeChecked();
  }
  const deleteFiles = dialog.getByRole("checkbox", {
    name: "Delete files",
    exact: true,
  });
  await deleteFiles.check();
  await expect(write).toBeChecked();
  await expect(
    dialog.getByRole("checkbox", { name: "Read files", exact: true }),
  ).toBeChecked();
  await write.uncheck();
  await expect(deleteFiles).not.toBeChecked();
  expect(confirmations).toEqual([]);
  await dialog.getByRole("button", { name: "Save role", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  const response = await page.request.get("/api/v1/roles");
  const roles = (await response.json()) as Role[];
  const saved = roles.find((item) => item.name === "Backup restoration crew");
  expect(saved?.permissions).toContain("server.operate");
  expect(saved?.permissions).not.toContain("server.backups.restore");
  expect(saved?.permissions).not.toContain("server.files.write");
  await page.getByRole("button", { name: "Admin", exact: true }).click();
  const builtin = page.getByRole("dialog", { name: "View role", exact: true });
  await expect(
    builtin.getByRole("checkbox", { name: "Manage users", exact: true }),
  ).toBeChecked();
  await expect(
    builtin.getByRole("checkbox", { name: "Manage users", exact: true }),
  ).toBeDisabled();
});

async function setupFileReader(
  page: Page,
  request: APIRequestContext,
  baseURL: string | undefined,
) {
  await login(page, "viewer");
  const { csrf_token } = await loginWithApi(request);
  const headers = { "X-CSRF-Token": csrf_token, Origin: baseURL! };
  const role = await createServerRole(request, headers, {
    name: "File reader",
    permissions: [Permission.ServerView, Permission.ServerFilesRead],
  });
  await addServerMember(request, headers, {
    serverID: seedServerIDs.survival,
    username: "viewer",
    roleID: role.id,
  });
  return { role, headers };
}

test("file reader layout on desktop and mobile", async ({
  page,
  request,
  baseURL,
}) => {
  await setupFileReader(page, request, baseURL);
  await page.goto("/#servers/survival/files");
  await expect(
    page.getByRole("button", { name: "eula.txt", exact: true }),
  ).toBeVisible();
  await page.setViewportSize({ width: 1400, height: 1200 });
  await waitForRootFolderSizes(page);
  await screenshot(page, "file-reader.png");
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "file-reader-mobile.png");
});

test("file access hides unauthorized writing and deletion while preserving reading and operation", async ({
  page,
  request,
  baseURL,
}) => {
  const { role, headers } = await setupFileReader(page, request, baseURL);
  expect(
    (
      await request.post("/api/v1/servers/survival/files", {
        headers,
        data: {
          operation: "rename",
          path: "/ops.json",
          destination: "/reader.zip",
        },
      })
    ).ok(),
  ).toBeTruthy();
  await page.goto("/#servers/survival/files");
  const tabs = page.getByRole("navigation", {
    name: "Server operations",
    exact: true,
  });
  await expect(
    tabs.getByRole("link", { name: "Files", exact: true }),
  ).toBeVisible();
  await expect(
    tabs.getByRole("link", { name: "Console", exact: true }),
  ).toBeVisible();
  await expect(
    tabs.getByRole("link", { name: "Backups", exact: true }),
  ).toHaveCount(0);
  for (const name of [
    "Upload Files",
    "Create file",
    "Create folder",
    "Rename",
    "Permissions",
    "Move",
    "Archive",
    "Delete",
  ])
    await expect(page.getByRole("button", { name, exact: true })).toHaveCount(
      0,
    );
  await expect(
    page.getByRole("row").filter({
      has: page.getByRole("button", { name: "config", exact: true }),
    }),
  ).toContainText(/\d+ B/);
  const menu = await openFileActions(page, "reader.zip");
  await expect(menu.getByRole("menuitem", { name: "Download" })).toBeEnabled();
  await expect(menu.getByRole("menuitem", { name: "Checksum" })).toBeEnabled();
  await expect(menu.getByRole("menuitem", { name: "Rename" })).toHaveCount(0);
  await expect(menu.getByRole("menuitem", { name: "Delete" })).toHaveCount(0);
  await expect(menu.getByRole("menuitem", { name: "Extract" })).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("checkbox")).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
  const files = await page.evaluateHandle(() => {
    const transfer = new DataTransfer();
    transfer.items.add(new File(["read only"], "forbidden.txt"));
    return transfer;
  });
  const browser = page.getByRole("region", {
    name: "File browser",
    exact: true,
  });
  await browser.dispatchEvent("dragenter", { dataTransfer: files });
  await expect(
    page.getByText("Release to upload", { exact: true }),
  ).toHaveCount(0);
  await browser.dispatchEvent("drop", { dataTransfer: files });
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "forbidden.txt", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "eula.txt", exact: true }).click();
  await expect(page.getByRole("textbox")).toHaveAttribute("readonly", "");
  await expect(
    page.getByRole("button", { name: "Save file", exact: true }),
  ).toHaveCount(0);
  expect(
    (await page.request.get("/api/v1/servers/survival/console")).status(),
  ).toBe(200);
  await page.goto("/#servers/survival/console");
  await expect(
    page.getByRole("combobox", { name: "Command", exact: true }),
  ).toHaveCount(0);
  expect(
    (
      await request.put(`/api/v1/roles/${role.id}`, {
        headers,
        data: {
          name: "File reader",
          scope: "server",
          permissions: [
            "server.view",
            "server.files.read",
            "server.files.write",
          ],
        },
      })
    ).ok(),
  ).toBeTruthy();
  await page.goto("/#servers/survival/files");
  await page.reload();
  await expect(
    page.getByRole("button", { name: "Create file", exact: true }),
  ).toBeEnabled();
  const writeMenu = await openFileActions(page, "eula.txt");
  await expect(
    writeMenu.getByRole("menuitem", { name: "Rename" }),
  ).toBeEnabled();
  await expect(writeMenu.getByRole("menuitem", { name: "Delete" })).toHaveCount(
    0,
  );
  await expect(
    page.getByRole("button", { name: "Delete", exact: true }),
  ).toHaveCount(0);
});
