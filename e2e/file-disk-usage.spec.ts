import { test, expect } from "./fixtures";
import { login, openServerTab } from "./screens";

test("folder totals arrive automatically without blocking or reordering the live listing", async ({
  page,
}) => {
  await login(page);
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/servers/*/files", async (route) => {
    const r = route.request();
    if (r.method() === "POST" && r.postDataJSON().operation === "disk.usage")
      await gate;
    await route.continue();
  });
  try {
    await openServerTab(page, "files", "Files");
    const folder = page
      .getByRole("row")
      .filter({
        has: page.getByRole("button", { name: "config", exact: true }),
      });
    await expect(folder).toBeVisible();
    const names = page.locator(".file-list tbody .file-name-column");
    const before = await names.allTextContents();
    await expect(
      page.getByRole("button", { name: "Calculate folder sizes" }),
    ).toHaveCount(0);
    release();
    await expect(folder).toContainText(/\d+ B/);
    expect(await names.allTextContents()).toEqual(before);
    await folder.getByRole("button", { name: "config", exact: true }).click();
    const fabric = page
      .getByRole("row")
      .filter({
        has: page.getByRole("button", { name: "fabric", exact: true }),
      });
    await expect(fabric).toContainText(/\d+ B/);
  } finally {
    release();
  }
});
