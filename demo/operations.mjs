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

export async function backup({ page, click, type, hold, expect }) {
  const table = named(page, "table", "Server backups");
  const snapshot = table.getByRole("row").filter({ hasText: "Save data only" });
  await expect(table).toHaveCount(0);
  await click(named(page, "button", "Create backup"));
  await hold(900);
  await click(named(page, "menuitem", "Save data only"));
  await expect(snapshot).toBeVisible();
  await hold(680);
  await click(snapshot.getByRole("button", { name: /^Backup actions for / }));
  await click(named(page, "menuitem", "Rename backup"));
  const rename = named(page, "dialog", "Rename backup");
  const field = named(rename, "textbox", "Backup name");
  const name = `${serverName} checkpoint`;
  await type(field, name);
  await field.press("Enter");
  await expect(rename).toHaveCount(0);
  await expect(snapshot).toContainText(name);
  await hold(1800);
}
