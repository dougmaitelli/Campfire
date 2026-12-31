import type { Page } from "@playwright/test";
import { test, expect, seedServerIDs } from "./fixtures";
import { loginWithAPI } from "./auth";
import { mockServerStatus } from "./screens";
import type { FileRequest, FileResult } from "../web/src/api/files";
import { RuntimeState, ServerAction } from "../web/src/contracts/domains";

async function openProperties(page: Page) {
  await page.goto("/#servers/survival/files");
  const state = page.locator(".page-header .server-state");
  await expect(state).toBeVisible();
  await expect(state).not.toContainText("Unavailable");
  await page
    .getByRole("button", { name: "server.properties", exact: true })
    .click();
  return page.getByRole("textbox", {
    name: "/server.properties",
    exact: true,
  });
}

test("files can be edited and saved while a server starts", async ({
  page,
}) => {
  await loginWithAPI(page.request);
  await mockServerStatus(page, seedServerIDs.survival, () => ({
    server_id: seedServerIDs.survival,
    state: RuntimeState.Starting,
    ready: false,
    busy: true,
    file_system_busy: false,
    disk_quota_enforced: true,
    operation: ServerAction.Start,
    operation_state: "running",
  }));
  const read = page.waitForResponse(
    (response) =>
      response.url().endsWith("/servers/survival/files") &&
      (response.request().postDataJSON() as FileRequest).operation === "read",
  );
  const editor = await openProperties(page);
  await expect(editor).toBeEditable();
  const { revision } = (await (await read).json()) as FileResult;
  expect(revision).toBeTruthy();
  await editor.fill("motd=Community server maintenance\n");
  const unsaved = page
    .getByRole("status")
    .filter({ hasText: "Unsaved changes" });
  await expect(unsaved).toBeVisible();
  const write = page.waitForRequest(
    (request) =>
      request.url().endsWith("/servers/survival/files") &&
      (request.postDataJSON() as FileRequest).operation === "write",
  );
  await page.getByRole("button", { name: "Save file", exact: true }).click();
  const request = await write;
  expect(request.headers()["if-match"]).toBe(`"${revision}"`);
  expect(request.headers()["if-none-match"]).toBeUndefined();
  expect(request.postDataJSON()).not.toHaveProperty("revision");
  await expect(unsaved).toBeHidden();
  await page.reload();
  await page
    .getByRole("button", { name: "server.properties", exact: true })
    .click();
  await expect(editor).toHaveValue("motd=Community server maintenance\n");
});

for (const [state, locked] of [
  [RuntimeState.Running, true],
  [RuntimeState.Paused, false],
] as const) {
  test(`files stay read-only ${locked ? "during backup" : "while paused"}`, async ({
    page,
  }) => {
    await loginWithAPI(page.request);
    await mockServerStatus(page, seedServerIDs.survival, () => ({
      server_id: seedServerIDs.survival,
      state,
      ready: state === RuntimeState.Running,
      busy: locked,
      file_system_busy: locked,
      disk_quota_enforced: true,
      ...(locked && {
        operation: ServerAction.Backup,
        operation_state: "running",
      }),
    }));
    const editor = await openProperties(page);
    await expect(editor).toBeVisible();
    await expect(editor).not.toBeEditable();
  });
}
