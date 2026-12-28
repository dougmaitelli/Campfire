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
