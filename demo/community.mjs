import { serverName } from "./provision.mjs";

const named = (scope, role, name) =>
  scope.getByRole(role, { name, exact: true });
const gameAddress = "play.lanterngrove.example:25565";

export async function gameIntegration({ page, click, hold, expect }) {
  const readings = named(page, "group", "Game data");
  await expect(readings).toContainText("3 / 20");
  await expect(readings).toContainText("Overworld");
  await click(named(readings, "button", "Show details"));
  await expect(readings).toContainText("Online players");
  for (const player of ["Alex", "Sam", "Morgan"]) {
    await expect(readings).toContainText(player);
  }
  await hold(1500);

  const tabs = named(page, "navigation", "Server operations");
  await click(named(tabs, "link", "Activity"));
  const activity = named(page, "region", "Activity");
  const title = "Alex joined the server";
  const entry = named(activity, "button", title);
  await entry.scrollIntoViewIfNeeded();
  await hold(680);
  await click(entry);
  const details = named(page, "dialog", title);
  await expect(details.getByText("Alex", { exact: true })).toBeVisible();
  await expect(details.locator("img, video")).toHaveCount(0);
}

export async function installGameClub({ page, click, hold, expect }, archive) {
  await click(named(page, "button", "Install plugin"));
  const install = named(page, "dialog", "Install plugin");
  const upload = install.getByLabel("Plugin package");
  await upload.hover();
  await hold(350);
  await upload.setInputFiles(archive);
  await expect(install).toContainText("Find a party");
  await hold(900);
  await click(named(install, "button", "Install plugin"));

  const plugin = named(page, "dialog", "Game club");
  await click(named(plugin, "tab", "Settings"));
  await click(plugin.getByRole("checkbox", { name: serverName }));
  await click(named(plugin, "button", "Save changes"));
  await click(named(plugin, "button", "Enable plugin"));
  const approval = named(page, "dialog", "Enable plugin?");
  await expect(approval).toContainText("example.club");
  await expect(approval).toContainText(serverName);
  await hold(1100);
  await click(named(approval, "button", "Approve and enable"));
  await expect(plugin.getByText("Enabled", { exact: true })).toBeVisible();
}

export async function invitePlayers({ page, click, hold, expect }) {
  await click(page.getByRole("link", { name: /Find a party.*Game club/ }));
  const club = page
    .frameLocator('iframe[title="Find a party"]')
    .frameLocator("iframe");
  await expect(named(club, "heading", serverName)).toBeVisible();
  await hold(650);
  await click(named(club, "button", "Invite players"));
  const dialog = named(page, "dialog", "Run plugin action");
  await expect(dialog).toContainText("example.club");
  await expect(dialog).toContainText(serverName);
  await hold(1100);
  await click(named(dialog, "button", "Run now"));
  await expect(club.getByRole("status")).toHaveText("Invitation queued.");
}

// Register only the E2E harness's in-process Discord double, off camera.
export async function prepareDiscord({ page, expect }) {
  const session = await page.request.get("/api/v1/auth/session");
  await expect(session).toBeOK();
  const { csrf_token } = await session.json();
  const connection = await page.request.put("/api/v1/integrations/discord", {
    headers: { "X-CSRF-Token": csrf_token, Origin: new URL(page.url()).origin },
    data: {
      enabled: true,
      guild_id: "200",
      token: "campfire-test-discord-token",
    },
  });
  await expect(connection).toBeOK();
}

export async function discordCard({ page, click, hold, expect }) {
  await click(named(page, "button", "More server actions"));
  await click(named(page, "menuitem", "Edit server"));
  const drawer = named(page, "dialog", "Edit server");
  await click(named(drawer, "button", "Integrations"));
  await click(named(drawer, "button", "Add integration"));
  await click(named(drawer, "combobox", "Discord channel"));
  await click(named(page, "option", "#server-updates"));
  for (const field of [
    "Show a live server card",
    "Players",
    "Capacity",
    "Online players",
  ]) {
    await click(named(drawer, "checkbox", field));
  }

  const preview = named(drawer, "region", "Server card preview");
  await expect(preview.getByText(serverName, { exact: true })).toBeVisible();
  await expect(preview.getByText("3 / 20", { exact: true })).toBeVisible();
  await expect(preview).toContainText(gameAddress);
  await expect(preview).toContainText("Alex, Sam, Morgan");
  // Center the embed rather than leaving its footer behind the drawer actions.
  await preview.evaluate((element) =>
    element.scrollIntoView({ block: "center" }),
  );
  // Leave the destination as a draft: previewing does not publish anything.
  await hold(3200);
}

export async function statusPage({ page, click, type, hold, expect }) {
  const title = "Community server status";
  const slug = "community";
  await click(named(page, "button", "Create status page"));
  const editor = named(page, "dialog", "Create status page");
  await type(named(editor, "textbox", "Page title"), title);
  await type(named(editor, "textbox", "URL slug"), slug);
  await click(named(editor, "button", "Add server"));
  await click(named(editor, "combobox", "Server 1"));
  await click(named(page, "option", serverName));
  await expect(
    editor.getByLabel(`Public name for ${serverName}`, { exact: true }),
  ).toHaveValue(serverName);
  await hold(650);
  await click(named(editor, "button", "Create public page"));
  const link = named(page, "link", `/status/${slug}`);
  await expect(link).toBeVisible();
  await link.hover();
  await hold(700);
  // The admin link opens a new tab. Follow its published URL on the recorded tab.
  await page.goto(await link.evaluate((anchor) => anchor.href));
  await expect(named(page, "heading", title)).toBeVisible();
  const server = page
    .getByRole("listitem")
    .filter({ has: named(page, "heading", serverName) });
  await expect(server.getByText("Online", { exact: true })).toBeVisible();
  await expect(server.getByText(gameAddress, { exact: true })).toBeVisible();
  await hold(700);
  await click(named(server, "button", `Copy game address for ${serverName}`));
  await expect(
    named(server, "button", `Copied game address for ${serverName}`),
  ).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(
    gameAddress,
  );
  await hold(1550);
}
