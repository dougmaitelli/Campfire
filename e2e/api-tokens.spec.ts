import { test, expect, screenshot } from "./fixtures";
import { login, openProfileAction } from "./screens";

for (const width of [1400, 390]) {
  test(`new token secrets receive focus and remain in view above a populated list at ${width}px`, async ({
    page,
    baseURL,
  }) => {
    const session = await login(page);
    for (let index = 0; index < 30; index++) {
      const response = await page.request.post("/api/v1/tokens", {
        headers: { "X-CSRF-Token": session.csrf_token, Origin: baseURL! },
        data: {
          name: `Existing automation ${index}`,
          expires_in_days: 90,
          scopes: ["*"],
        },
      });
      expect(response.status()).toBe(201);
    }
    await page
      .getByRole("button", {
        name: "Account options for Developer",
        exact: true,
      })
      .click();
    await openProfileAction(page, "API tokens");
    await page.setViewportSize({ width, height: 844 });
    const drawer = page.getByRole("dialog", {
      name: "API tokens",
      exact: true,
    });
    const create = drawer.getByRole("button", {
      name: "Create token",
      exact: true,
    });
    await expect(drawer.getByRole("table").getByRole("row")).toHaveCount(31);
    await create.click();
    await drawer
      .getByRole("textbox", { name: "Name", exact: true })
      .fill("New automation");
    await drawer
      .getByRole("checkbox", {
        name: "All my current permissions",
        exact: true,
      })
      .uncheck();
    await drawer
      .getByRole("checkbox", { name: "Delete server", exact: true })
      .check();
    await expect(
      drawer.getByRole("textbox", { name: "Name", exact: true }),
    ).not.toBeInViewport();
    await create.click();
    const banner = drawer.getByRole("region", { name: "New token secret" });
    await expect(banner).toBeFocused();
    await expect(banner).toBeInViewport({ ratio: 1 });
    await expect(
      banner.getByRole("button", { name: "Copy token", exact: true }),
    ).toBeInViewport({ ratio: 1 });
    await expect(drawer.getByRole("table").getByRole("row")).toHaveCount(32);
  });
}

test("API tokens open as a list, create through a separate form, and return with a copyable secret", async ({
  page,
}) => {
  await login(page);
  await page
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  await openProfileAction(page, "API tokens");
  const drawer = page.getByRole("dialog", { name: "API tokens", exact: true });
  const create = drawer.getByRole("button", {
    name: "Create token",
    exact: true,
  });
  await expect(drawer.getByText("No active API tokens.")).toBeVisible();
  await expect(
    drawer.getByRole("textbox", { name: "Name", exact: true }),
  ).toHaveCount(0);

  await create.click();
  await expect(
    drawer.getByRole("textbox", { name: "Name", exact: true }),
  ).toBeFocused();
  await drawer.getByRole("button", { name: "Back", exact: true }).click();
  await expect(drawer.getByText("No active API tokens.")).toBeVisible();
  await create.click();
  await drawer
    .getByRole("textbox", { name: "Name", exact: true })
    .fill("Backup automation");
  const addIP = drawer.getByRole("button", { name: "Add IP or range" });
  for (const [i, ip] of [
    "192.0.2.1",
    "192.0.2.2",
    "",
    "invalid range",
  ].entries()) {
    await addIP.click();
    await drawer
      .getByRole("textbox", { name: `IP or range ${i + 1}`, exact: true })
      .fill(ip);
  }
  await drawer.getByRole("button", { name: "Remove IP or range 2" }).click();
  await create.click();

  await expect(drawer.getByRole("alert")).toContainText("IP or range 2:");
  const secondIP = drawer.getByRole("textbox", {
    name: "IP or range 2",
    exact: true,
  });
  await expect(secondIP).toHaveValue("invalid range");
  await secondIP.fill("2001:db8::/48");
  await create.click();

  const table = drawer.getByRole("table", { name: "Active tokens" });
  const banner = drawer.getByRole("region", { name: "New token secret" });
  await expect(
    table.getByRole("row").filter({ hasText: "Backup automation" }),
  ).toBeVisible();
  await expect(
    table.getByText("Allowed IPs: 192.0.2.1/32, 2001:db8::/48"),
  ).toBeVisible();
  await expect(banner).toBeVisible();
  await expect(
    drawer.getByRole("textbox", { name: "Name", exact: true }),
  ).toHaveCount(0);
  await expect(banner.getByRole("textbox")).toHaveCount(0);
  const secret = await banner.locator("code").textContent();
  expect(secret).toBeTruthy();
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await banner.getByRole("button", { name: "Copy token", exact: true }).click();
  await expect(
    banner.getByRole("button", { name: "Copied", exact: true }),
  ).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
    secret,
  );

  await create.click();
  await expect(table).toHaveCount(0);
  await expect(banner).toHaveCount(0);
  await drawer
    .getByRole("textbox", { name: "Name", exact: true })
    .fill("Audit reader");
  await drawer
    .getByRole("checkbox", { name: "All my current permissions", exact: true })
    .uncheck();
  await drawer
    .getByRole("checkbox", { name: "View audit log", exact: true })
    .check();
  await expect(
    drawer.getByRole("checkbox", { name: "View server", exact: true }),
  ).not.toBeChecked();
  await create.click();
  await expect(table.getByRole("row")).toHaveCount(3);
  await expect(
    table.getByRole("row").filter({ hasText: "Audit reader" }),
  ).toContainText("View audit log");
  await expect(banner.locator("code")).not.toHaveText(secret!);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(table).toBeVisible();
  await expect(banner).toBeVisible();

  const setup = drawer.getByText("Connect an AI agent (MCP)", { exact: true });
  const copyCommand = drawer.getByRole("button", {
    name: "Copy Codex command",
  });
  await setup.click();
  const latestSecret = await banner.locator("code").innerText();
  await copyCommand.click();
  await expect
    .poll(async () => {
      const command = await page.evaluate(() => navigator.clipboard.readText());
      return command.includes(latestSecret) && !command.includes(secret!);
    })
    .toBe(true);

  await drawer
    .getByRole("button", { name: "Close", exact: true })
    .last()
    .click();
  const profile = page.getByRole("dialog", { name: "My profile", exact: true });
  await profile.getByRole("button", { name: "Actions", exact: true }).click();
  await page.getByRole("menuitem", { name: "API tokens", exact: true }).click();
  await setup.click();
  await expect(copyCommand).toBeVisible();
  await screenshot(
    page,
    "api-tokens-mcp-mobile.png",
    drawer.locator(".mcp-setup"),
  );
  await copyCommand.click();
  await expect
    .poll(async () => {
      const command = await page.evaluate(() => navigator.clipboard.readText());
      return (
        command.startsWith("codex mcp add ") && !command.includes(latestSecret)
      );
    })
    .toBe(true);
});
