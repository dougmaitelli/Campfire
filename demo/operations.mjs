import { serverName } from "./provision.mjs";

const named = (scope, role, name) =>
  scope.getByRole(role, { name, exact: true });

export async function schedule({ page, click, hold, expect }) {
  const title = `${serverName} - Daily Backup at 3am`;
  await click(named(page, "button", "+ Create schedule"));
  const editor = named(page, "dialog", "Create schedule");
  await expect(named(editor, "combobox", "Server")).toHaveText(serverName);
  await expect(named(editor, "textbox", "Name")).toHaveValue(title);
  await hold(800);
  await click(named(editor, "button", "Save schedule"));
  const details = named(page, "button", `View details for ${title}`);
  await expect(details).toBeVisible();
  await hold(850);
  await click(details);
  const overview = named(page, "dialog", title);
  await expect(overview.getByText("0 3 * * *", { exact: true })).toBeVisible();
  await expect(named(overview, "checkbox", "Recurring")).toBeChecked();
  await hold(1850);
}

export async function openApiTokens({ page, click, expect }) {
  await click(named(page, "button", "Account options for Developer"));
  await click(named(page, "button", "My profile"));
  const profile = named(page, "dialog", "My profile");
  await click(named(profile, "button", "Actions"));
  await click(named(page, "menuitem", "API tokens"));
  const drawer = named(page, "dialog", "API tokens");
  await expect(drawer.getByText("No active API tokens.")).toBeVisible();
}

export async function connectAgent({ page, click, hold, expect }) {
  const drawer = named(page, "dialog", "API tokens");
  await click(drawer.getByText("Connect an AI agent (MCP)", { exact: true }));
  await expect(named(drawer, "button", "Copy Codex command")).toBeVisible();
  await hold(1000);
  await click(named(drawer, "button", "Claude Code"));
  await hold(650);
  await click(named(drawer, "button", "Copy Claude Code command"));
  const command = await page.evaluate(() => navigator.clipboard.readText());
  expect(command).toMatch(/^claude mcp add /);
  expect(command).toContain(`${new URL(page.url()).origin}/mcp`);
  expect(command).toContain("Bearer ${CAMPFIRE_TOKEN}");
}
