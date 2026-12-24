import { test, expect, screenshot, prepareScreenshot } from "./fixtures";
import type { Page as Paginated } from "../web/src/api/pagination";
import type { ExecutionHistoryItem } from "../web/src/api/activity";
import { login, openScreen, selectFileAction, openServerTab } from "./screens";
import { ExecutionState } from "../web/src/contracts/domains";

test("Overview and Servers collapse into rows while simple lists stay tables", async ({
  page,
}) => {
  await login(page);
  await page.setViewportSize({ width: 1600, height: 1000 });
  await screenshot(page, "dashboard-wide.png");
  await page.setViewportSize({ width: 1000, height: 1000 });
  await screenshot(page, "overview-server-rows.png");
  await page.setViewportSize({ width: 320, height: 800 });
  await prepareScreenshot(page);
  await expect(page.locator(".overview-metrics")).toHaveScreenshot([
    "crops",
    "overview-tiles-narrow.png",
  ]);
  await page.setViewportSize({ width: 390, height: 844 });
  await page
    .getByRole("button", { name: "Open navigation", exact: true })
    .click();
  const navigation = page.getByRole("dialog", {
    name: "Main navigation",
    exact: true,
  });
  await screenshot(page, "sidebar-mobile.png", navigation);
  await navigation.getByRole("link", { name: "Servers", exact: true }).click();
  await expect(navigation).toBeHidden();
  await expect(
    page.getByRole("heading", { name: "Servers", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("table", { name: "Game servers", exact: true }),
  ).toBeVisible();
  await page.setViewportSize({ width: 1000, height: 1000 });
  await screenshot(page, "servers-rows.png");
  await openScreen(page, "sparks", "Sparks");
  await page.setViewportSize({ width: 1000, height: 1000 });
  await screenshot(page, "sparks-compact.png");
  await page.setViewportSize({ width: 940, height: 900 });
  await page
    .getByRole("button", { name: "View details for Europe", exact: true })
    .click();
  const spark = page.getByRole("dialog", { name: /^Europe/ });
  await expect(spark).toBeVisible();
  await spark
    .getByRole("button", { name: "Close", exact: true })
    .first()
    .click();
  await page.route("**/api/v1/schedules/executions?*", async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as Paginated<ExecutionHistoryItem>;
    await route.fulfill({
      response,
      json: {
        ...body,
        items: body.items.map((run) => ({
          ...run,
          state: ExecutionState.Failed,
          can_retry_operation: true,
          message: "Server restart failed.",
        })),
      },
    });
  });
  await openScreen(page, "schedules", "Schedules");
  await page.setViewportSize({ width: 1000, height: 1000 });
  await expect(
    page.getByRole("button", { name: "Retry", exact: true }),
  ).toBeVisible();
  await screenshot(page, "schedules-compact.png");
});

test("simple user and role tables remain usable on mobile", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "users", "Users");
  await page.setViewportSize({ width: 320, height: 800 });
  await page
    .getByRole("button", { name: "Edit user Developer", exact: true })
    .click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toBeHidden();

  await openScreen(page, "roles", "Roles");
  await page.setViewportSize({ width: 320, height: 800 });
  await page.getByRole("button", { name: "Admin", exact: true }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
});

test("mobile navigation supports dismissal, account controls and desktop resizing", async ({
  page,
}) => {
  await login(page);
  await page.setViewportSize({ width: 390, height: 844 });
  const toggle = page.getByRole("button", {
    name: "Open navigation",
    exact: true,
  });
  const navigation = page.getByRole("dialog", {
    name: "Main navigation",
    exact: true,
  });
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await expect(
    navigation.getByRole("link", { name: "Overview", exact: true }),
  ).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(
    navigation.getByRole("button", { name: "Close navigation", exact: true }),
  ).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(navigation).toBeHidden();
  await expect(toggle).toBeFocused();
  await toggle.click();
  await page.mouse.click(380, 100);
  await expect(navigation).toBeHidden();
  await toggle.click();
  await navigation
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  const plugins = navigation.getByRole("link", {
    name: "Plugins",
    exact: true,
  });
  await expect(plugins).toHaveCount(1);
  await page.keyboard.press("Escape");
  await expect(navigation).toBeVisible();
  await expect(
    navigation.getByRole("button", { name: "My profile", exact: true }),
  ).toBeHidden();
  await plugins.click();
  await expect(navigation).toBeHidden();
  await expect(
    page.getByRole("heading", { name: "Plugins", level: 1 }),
  ).toBeVisible();
  await toggle.click();
  await navigation
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  await navigation
    .getByRole("button", { name: "My profile", exact: true })
    .click();
  const profile = page.getByRole("dialog", { name: "My profile", exact: true });
  await profile.getByRole("button", { name: "Actions", exact: true }).click();
  await page.getByRole("menuitem", { name: "API tokens", exact: true }).click();
  const tokens = page.getByRole("dialog", { name: "API tokens", exact: true });
  await expect(tokens).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(tokens).toBeHidden();
  await expect(profile).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(profile).toBeHidden();
  await expect(navigation).toBeVisible();
  await navigation
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  await navigation
    .getByRole("button", { name: "My profile", exact: true })
    .click();
  await profile.getByRole("button", { name: "Actions", exact: true }).click();
  await page.getByRole("menuitem", { name: "API tokens", exact: true }).click();
  await page.setViewportSize({ width: 1400, height: 900 });
  await expect(navigation).toBeHidden();
  await expect(tokens).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(tokens).toBeHidden();
  await expect(profile).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(profile).toBeHidden();
  await expect(
    page.getByRole("navigation", { name: "Main navigation", exact: true }),
  ).toBeVisible();
});

test("mobile file rows keep selection, downloads and file details available", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page.setViewportSize({ width: 390, height: 844 });
  await prepareScreenshot(page);
  await expect(page.locator(".server-file-browser")).toHaveScreenshot([
    "crops",
    "server-files-mobile.png",
  ]);
  await page
    .getByRole("checkbox", { name: "Select all items", exact: true })
    .check();
  await expect(
    page.getByRole("checkbox", {
      name: "Select server.properties",
      exact: true,
    }),
  ).toBeChecked();
  await page
    .getByRole("checkbox", { name: "Select all items", exact: true })
    .uncheck();
  const download = page.waitForEvent("download");
  await selectFileAction(page, "server.properties", "Download");
  expect((await download).suggestedFilename()).toBe("server.properties");
  await page
    .getByRole("button", { name: "server.properties", exact: true })
    .click();
  await expect(
    page.getByRole("textbox", { name: /server\.properties$/ }),
  ).toBeVisible();
});

test("an empty console shows its waiting state", async ({ page }) => {
  await login(page);
  await page.route("**/api/v1/servers/survival/console/stream", (route) =>
    route.fulfill({
      contentType: "text/event-stream",
      body: "event: ready\ndata: {}\n\nevent: ended\ndata: {}\n\n",
    }),
  );
  await page.goto("/#servers/survival/console");
  await expect(
    page.getByText("Waiting for server output…", { exact: true }),
  ).toBeVisible();
});

test("long console output remains readable after resizing to mobile", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  await page.setViewportSize({ width: 390, height: 844 });
  await page
    .getByRole("combobox", { name: "Command", exact: true })
    .fill(`say ${"console-output-".repeat(20)}END`);
  await page.getByRole("button", { name: "Send command", exact: true }).click();
  await expect(
    page.getByRole("combobox", { name: "Command", exact: true }),
  ).toHaveValue("");
  await expect(
    page.getByRole("region", { name: "Console output", exact: true }),
  ).toContainText("END");
  await expect(page.locator(".xterm-accessibility-tree")).toContainText("END");
  await expect(page.locator(".xterm-rows")).toContainText("END");
  await prepareScreenshot(page);
  await expect(page.locator(".server-terminal-window")).toHaveScreenshot([
    "crops",
    "console-long-output-mobile.png",
  ]);
  await page.setViewportSize({ width: 1400, height: 1100 });
  await expect(page.locator(".xterm-accessibility-tree")).toContainText("END");
  await expect(page.locator(".xterm-rows")).toContainText("END");
  await prepareScreenshot(page);
  await expect(page.locator(".server-terminal-window")).toHaveScreenshot([
    "crops",
    "console-long-output.png",
  ]);
});
