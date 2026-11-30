import { test, expect } from "./fixtures";
import { login, openServerTab } from "./screens";

test("filename search reveals a nested match without opening or selecting it", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  const filesTab = page.getByRole("link", { name: "Files", exact: true });
  await expect(filesTab).toBeFocused();
  await page.keyboard.press("Control+f");
  await expect(page.getByRole("searchbox")).toBeFocused();
  await page.keyboard.press("Escape");
  const outside = page.getByRole("link", { name: "Console", exact: true });
  await outside.focus();
  await page.keyboard.press("Control+f");
  await expect(page.getByRole("searchbox")).toHaveCount(0);
  await page.getByRole("button", { name: "config", exact: true }).click();
  const listing = page.locator(".file-list");
  const before = await listing.boundingBox();
  await page.keyboard.press("Control+f");
  await expect(page.getByRole("searchbox")).toBeFocused();
  expect((await listing.boundingBox())?.y).toBe(before?.y);
  const toggle = await page
    .getByRole("button", { name: "Find a file" })
    .boundingBox();
  const overlay = await page.locator(".file-name-search").boundingBox();
  expect(overlay!.x + overlay!.width).toBeLessThan(toggle!.x);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("searchbox")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Find a file" })).toBeFocused();
  await page.keyboard.press("Meta+f");
  await page
    .getByRole("searchbox", { name: "Filename in /config/ and its subfolders" })
    .fill("SETTINGS");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.getByText("1 matching file.")).toBeVisible();
  await expect(page.locator(".file-name-search")).toHaveScreenshot([
    "crops",
    "file-search.png",
  ]);
  await page
    .getByRole("button", { name: "fabric/settings.json", exact: true })
    .click();
  await expect(
    page.getByRole("textbox", { name: "/config/fabric/settings.json" }),
  ).toHaveCount(0);
  const row = listing.getByRole("row").filter({
    has: page.getByRole("button", { name: "settings.json", exact: true }),
  });
  await expect(row).toBeFocused();
  await expect(row.getByRole("checkbox")).not.toBeChecked();
  await expect(
    page
      .getByRole("navigation", { name: "File directory" })
      .getByRole("button", { name: "fabric" }),
  ).toBeVisible();
});

test("content search previews a matching line and reveals its file", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page.keyboard.press("Control+f");
  await page.getByRole("checkbox", { name: "Search file contents" }).check();
  await page.getByRole("searchbox").fill("MAXVIEWDISTANCE");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.locator(".file-match-excerpt")).toContainText(
    'Line 3:   "maxViewDistance": 12',
  );
  await page
    .getByRole("button", { name: "config/fabric/settings.json", exact: true })
    .click();
  const row = page.locator("tr[data-search-match]");
  await expect(row).toBeFocused();
  await expect(row.getByRole("checkbox")).not.toBeChecked();
});

test("content search marks an oversized file as unsearched", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page
    .locator('input[type="file"]')
    .setInputFiles({
      name: "oversize-search.txt",
      mimeType: "text/plain",
      buffer: Buffer.alloc(1024 * 1024 + 1, 120),
    });
  await expect(
    page.getByRole("button", { name: "oversize-search.txt", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Find a file" }).click();
  await page.getByRole("checkbox", { name: "Search file contents" }).check();
  await page.getByRole("searchbox").fill("unmatched-fixture-text");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "0 matching files." }),
  ).toContainText("Results are incomplete.");
});

test("arrow keys can navigate back to the revealed row", async ({ page }) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page.keyboard.press("Control+f");
  await page.getByRole("searchbox").fill("eula");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await page
    .locator(".file-name-search")
    .getByRole("button", { name: "eula.txt" })
    .click();
  const row = page.locator("tr[data-search-match]");
  await expect(row).toBeFocused();
  await expect(row.getByRole("checkbox")).not.toBeChecked();
  await page.keyboard.press("ArrowDown");
  await expect(row).not.toBeFocused();
  await page.keyboard.press("ArrowUp");
  await expect(row).toBeFocused();
  await expect(row.getByRole("checkbox")).toBeChecked();
});

test("revealing a stale binary match reports its disappearance without downloading", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  const operations: string[] = [];
  await page.route("**/api/v1/servers/survival/files", (route) => {
    const { operation } = route.request().postDataJSON();
    operations.push(operation);
    return route.fulfill({
      json:
        operation === "search"
          ? {
              server_id: "survival",
              path: "/",
              entries: [
                {
                  name: "world/gone.dat",
                  kind: "file",
                  size: 123,
                  modified_at: "2026-01-01T00:00:00Z",
                },
              ],
            }
          : { server_id: "survival", path: "/world/", entries: [] },
    });
  });
  await page.getByRole("button", { name: "Find a file" }).click();
  await page.getByRole("searchbox").fill("gone");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await page.getByRole("button", { name: "world/gone.dat" }).click();
  await expect(
    page.getByText("gone.dat is no longer in this folder.", { exact: false }),
  ).toBeVisible();
  expect(operations).toEqual(["search", "list"]);
  await expect(page.locator("[data-search-match]")).toHaveCount(0);
});

test("partial filename searches do not report a definitive empty result", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page.route("**/api/v1/servers/survival/files", (route) =>
    route.fulfill({
      json: { server_id: "survival", path: "/", incomplete: true },
    }),
  );
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Find a file" }).click();
  await page.getByRole("searchbox").fill("missing");
  await expect(page.locator(".file-name-search")).toBeInViewport({ ratio: 1 });
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "0 matching files." }),
  ).toContainText("Results are incomplete.");
});

test("failed file listings use the table error state and retry to a real empty folder", async ({
  page,
}) => {
  await login(page);
  let fail = true;
  await page.route("**/api/v1/servers/survival/files", (route) =>
    route.fulfill(
      fail
        ? { status: 403, json: { error: "File access is unavailable." } }
        : { json: { server_id: "survival", path: "/", entries: [] } },
    ),
  );
  await page.goto("/#servers/survival/files");
  const browser = page.getByRole("region", {
    name: "File browser",
    exact: true,
  });
  const empty = browser.getByText("This folder is empty.", { exact: true });
  await expect(
    browser.getByRole("heading", { name: "Unable to load Files" }),
  ).toBeVisible();
  await expect(browser.getByRole("alert")).toContainText(
    "File access is unavailable.",
  );
  await expect(empty).toHaveCount(0);
  fail = false;
  await browser.getByRole("button", { name: "Try again", exact: true }).click();
  await expect(empty).toBeVisible();
  await expect(browser.getByRole("alert")).toHaveCount(0);
});

test("failed navigation preserves listed files and offers a retry without a stale error", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  const browser = page.getByRole("region", {
    name: "File browser",
    exact: true,
  });
  await page.route("**/api/v1/servers/survival/files", (route) =>
    route.fulfill({
      status: 403,
      json: { error: "File access is unavailable." },
    }),
  );
  await browser.getByRole("button", { name: "world", exact: true }).click();
  await expect(browser.getByRole("alert")).toContainText(
    "File access is unavailable.",
  );
  await expect(
    browser.getByRole("button", { name: "server.properties", exact: true }),
  ).toBeVisible();
  await expect(
    browser.getByText("This folder is empty.", { exact: true }),
  ).toHaveCount(0);
  await page.unroute("**/api/v1/servers/survival/files");
  await browser.getByRole("button", { name: "Try again", exact: true }).click();
  await expect(browser.getByRole("alert")).toHaveCount(0);
  await expect(
    browser.getByRole("button", { name: "level.dat", exact: true }),
  ).toBeVisible();
  await expect(
    browser.getByRole("button", { name: "server.properties", exact: true }),
  ).toHaveCount(0);
});
