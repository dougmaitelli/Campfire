import { test, expect, screenshot } from "./fixtures";
import { login, openScreen, openServerEditor } from "./screens";

for (const kind of ["Server", "Spark"] as const) {
  test(`${kind} resource inputs share a row when wide and stack on mobile`, async ({
    page,
  }) => {
    await login(page);
    const drawer = page.getByRole("dialog");
    if (kind === "Server") {
      await openServerEditor(page);
      await drawer.getByRole("button", { name: "Next: Variables" }).click();
      await drawer
        .getByRole("button", { name: "Next: Resources & ports" })
        .click();
    } else {
      await openScreen(page, "sparks", "Sparks");
      await page.getByRole("button", { name: "+ Add Spark" }).click();
      await drawer.getByLabel("Name", { exact: true }).fill("Test node");
      await drawer
        .getByRole("button", { name: "Next: Resources & networking" })
        .click();
    }
    const inputs = ["CPU cores", "Memory", "Disk"].map((name) =>
      drawer.getByRole("spinbutton", { name, exact: true }),
    );
    const tops = () =>
      Promise.all(inputs.map(async (input) => (await input.boundingBox())!.y));
    expect(new Set(await tops()).size).toBe(1);
    await page.setViewportSize({ width: 320, height: 844 });
    const [cpu, memory, disk] = await tops();
    expect(memory).toBeGreaterThan(cpu!);
    expect(disk).toBeGreaterThan(memory!);
    for (const input of inputs.slice(1)) {
      await input.fill("1024");
      await expect(input).toHaveValue("1024");
      expect(
        await input.evaluate((el) => el.scrollWidth <= el.clientWidth),
      ).toBe(true);
    }
  });
}

test("drawer Save actions disable until required fields are provided", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "roles", "Roles");
  await page
    .getByRole("button", { name: "+ Create role", exact: true })
    .click();
  const dialog = page.getByRole("dialog", { name: "Create role", exact: true });
  await expect(dialog.getByRole("checkbox")).toHaveCount(18);
  const save = dialog.getByRole("button", { name: "Save role", exact: true });
  await expect(save).toBeEnabled();
  await dialog.getByLabel("Name", { exact: true }).fill("");
  await expect(save).toBeDisabled();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(save).toBeDisabled();
  await dialog.getByLabel("Name", { exact: true }).fill("File readers");
  await expect(save).toBeEnabled();
  await page.setViewportSize({ width: 1400, height: 900 });
  await expect(save).toBeEnabled();
});

test("wizard Next disables immediately for missing and invalid required fields", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "sparks", "Sparks");
  await page.getByRole("button", { name: "+ Add Spark", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Add Spark", exact: true });
  const name = dialog.getByLabel("Name", { exact: true });
  const next = dialog.getByRole("button", {
    name: "Next: Resources & networking",
    exact: true,
  });
  await expect(next).toBeDisabled();
  await name.fill("   ");
  await expect(next).toBeDisabled();
  await name.fill("Test node");
  await expect(next).toBeEnabled();
  await next.click();
  const access = dialog.getByRole("button", {
    name: "Next: Access",
    exact: true,
  });
  const cpu = dialog.getByLabel("CPU cores", { exact: true });
  await expect(access).toBeEnabled();
  await cpu.fill("");
  await expect(access).toBeDisabled();
  await cpu.fill("-1");
  await expect(access).toBeDisabled();
  await cpu.fill("1");
  await cpu.press("ArrowUp");
  await expect(cpu).toHaveValue("2");
  await cpu.press("ArrowDown");
  await expect(cpu).toHaveValue("1");
  await cpu.fill("4");
  await expect(access).toBeEnabled();
  await dialog
    .getByRole("button", { name: "Add port range", exact: true })
    .click();
  await screenshot(page, "spark-resources-networking.png", dialog);
  await dialog.getByRole("button", { name: "Back", exact: true }).click();
  await name.fill("");
  await expect(next).toBeDisabled();
  await name.fill("Test node");
  await next.click();
  await access.click();
  await screenshot(page, "spark-access.png", dialog);
  await dialog
    .getByRole("button", { name: "Next: Review", exact: true })
    .click();
  await expect(
    dialog.getByRole("button", { name: "Add Spark", exact: true }),
  ).toBeEnabled();
  await screenshot(page, "spark-review.png", dialog);
});

test("Spark disk stepping in TiB saves exact whole MiB", async ({ page }) => {
  await login(page);
  await openScreen(page, "sparks", "Sparks");
  await page.getByRole("button", { name: "+ Add Spark", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Add Spark", exact: true });
  await dialog.getByLabel("Name", { exact: true }).fill("Disk conversion");
  await dialog
    .getByRole("button", { name: "Next: Resources & networking" })
    .click();
  const disk = dialog.getByRole("spinbutton", { name: "Disk", exact: true });
  await disk.fill("1");
  await dialog.getByRole("combobox", { name: "Disk unit" }).click();
  await page.getByRole("option", { name: "TiB" }).click();
  await disk.press("ArrowUp");
  await dialog.getByRole("button", { name: "Next: Access" }).click();
  await dialog.getByRole("button", { name: "Next: Review" }).click();
  const saving = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/v1/sparks") &&
      response.request().method() === "POST",
  );
  await dialog.getByRole("button", { name: "Add Spark", exact: true }).click();
  const response = await saving;
  expect(response.request().postDataJSON()).toMatchObject({ disk_mb: 1048577 });
  expect(response.ok()).toBe(true);
});

test("drawer actions support keyboard navigation and dismiss before confirmations", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "sparks", "Sparks");
  await page
    .getByRole("button", { name: "View details for Europe", exact: true })
    .click();
  const drawer = page.getByRole("dialog", { name: /^Europe/ });
  await expect(
    drawer.getByText("Primary game server node", { exact: true }),
  ).toBeVisible();
  await screenshot(page, "spark-inspection.png", drawer);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "spark-inspection-mobile.png", drawer);
  await page.setViewportSize({ width: 1400, height: 900 });
  const trigger = drawer.getByRole("button", { name: "Actions", exact: true });
  const menu = drawer.getByRole("menu", { name: "Actions", exact: true });
  const reenroll = menu.getByRole("menuitem", {
    name: "Re-enroll",
    exact: true,
  });
  await trigger.click();
  await expect(menu).toBeVisible();
  await expect(
    menu.getByRole("menuitem", { disabled: false }).first(),
  ).toBeFocused();
  await page.keyboard.press("End");
  await expect(reenroll).toBeFocused();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(menu).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(menu).toBeHidden();
  await expect(drawer).toBeVisible();
  await expect(trigger).toBeFocused();
  await trigger.click();
  await drawer.getByRole("heading", { level: 2 }).click();
  await expect(menu).toBeHidden();
  await trigger.click();
  await reenroll.click();
  const confirmation = page.getByRole("dialog", {
    name: "Re-enroll Europe?",
    exact: true,
  });
  await expect(confirmation).toBeVisible();
  await confirmation
    .getByRole("button", { name: "Cancel", exact: true })
    .click();
  await expect(drawer).toBeVisible();
  await expect(menu).toBeHidden();
  await drawer
    .getByRole("button", { name: "Close", exact: true })
    .first()
    .click();
  await expect(drawer).toHaveCount(0);
});

test("server page actions open the transfer drawer", async ({ page }) => {
  await login(page);
  await openScreen(page, "servers", "Servers");
  await page
    .getByRole("button", { name: "Open Survival", exact: true })
    .click();
  await page
    .getByRole("button", { name: "More server actions", exact: true })
    .click();
  await page.getByRole("menuitem", { name: "Transfer", exact: true }).click();
  const transfer = page.getByRole("dialog", { name: /^Transfer/ });
  await expect(transfer).toBeVisible();
  await expect(
    transfer.getByRole("heading", { name: "Transfer history", exact: true }),
  ).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(1);
});

test("Spark re-enrollment warning is distinct from ordinary panel copy", async ({
  page,
}) => {
  await page.route("**/api/v1/sparks/mock-europe/enrollment", (route) =>
    route.fulfill({
      json: { token: "test-enrollment", expires_at: "2026-10-22T12:15:00Z" },
    }),
  );
  await login(page);
  await openScreen(page, "sparks", "Sparks");
  await page.getByRole("button", { name: "View details for Europe" }).click();
  await page.getByRole("button", { name: "Actions", exact: true }).click();
  await page.getByRole("menuitem", { name: "Re-enroll", exact: true }).click();
  await page
    .getByRole("dialog", { name: "Re-enroll Europe?" })
    .getByRole("button", { name: /continue/i })
    .click();
  const panel = page.getByRole("dialog", { name: /Re-enroll Spark/ });
  const warning = panel.getByText(/replaces the existing Spark credentials/i);
  const prose = panel.getByText(/run this on a Linux/i);
  await expect(warning).toBeVisible();
  await expect(warning).not.toHaveCSS(
    "color",
    await prose.evaluate((el) => getComputedStyle(el).color),
  );
});
