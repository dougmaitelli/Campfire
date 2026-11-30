import { expect, test } from "./fixtures";
import { login, openProfileAction } from "./screens";
const laptop =
  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIp3e4Bfxe/fBKJ/Kk6R0o8rRuMVYNrK2c9ut9LWGvdW";
const workstation =
  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMer87wvaBOLl1xC12nYqiClpukbjynCZLGYYmZegQsQ";
test("manage and independently revoke named SFTP keys from the profile menu", async ({
  page,
}) => {
  await login(page);
  const open = async () => {
    await page
      .getByRole("button", { name: "Account options for Developer" })
      .click();
    await openProfileAction(page, "SSH keys");
  };
  await open();
  const drawer = page.getByRole("dialog", { name: "SSH keys", exact: true });
  const add = drawer.getByRole("button", { name: "Add SSH key" });
  const input = drawer.getByRole("textbox", { name: "Public key" });
  await expect(drawer.getByText("No SSH keys registered.")).toBeVisible();
  await add.click();
  await drawer
    .getByRole("textbox", { name: "Name", exact: true })
    .fill("Laptop");
  await input.fill("-----BEGIN OPENSSH PRIVATE KEY-----");
  await add.click();
  await expect(drawer.getByRole("alert")).toContainText(
    "Do not submit a private key",
  );
  await input.fill(laptop);
  await add.click();
  await expect(drawer.getByText(/SHA256:NouIOD/)).toBeVisible();
  await add.click();
  await drawer
    .getByRole("textbox", { name: "Name", exact: true })
    .fill("Workstation");
  await input.fill(laptop + " duplicate");
  await add.click();
  await expect(drawer.getByRole("alert")).toContainText("already registered");
  await input.fill(workstation);
  await add.click();
  await expect(drawer.getByText("Workstation")).toBeVisible();
  await drawer
    .getByRole("row")
    .filter({ hasText: "Laptop" })
    .getByRole("button", { name: "Revoke", exact: true })
    .click();
  await page
    .getByRole("dialog", { name: "Revoke key", exact: true })
    .getByRole("button", { name: "Revoke", exact: true })
    .click();
  await expect(drawer.getByText("Laptop")).toHaveCount(0);
  await page.reload();
  await open();
  await expect(drawer.getByText("Workstation")).toBeVisible();
  await expect(drawer.getByText("Laptop")).toHaveCount(0);
});
