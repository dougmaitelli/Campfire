import { createHash } from "node:crypto";
import { test, expect } from "./fixtures";
import { login, selectFileAction, openServerTab } from "./screens";

test("verify a file's SHA-256 locally without fetching its contents", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  const requests: string[] = [];
  page.on("request", (r) => {
    if (r.method() === "POST" && r.url().endsWith("/files"))
      requests.push(r.postDataJSON().operation);
  });
  await selectFileAction(page, "server.properties", "Checksum");
  const dialog = page.getByRole("dialog", {
    name: "Checksum for server.properties",
  });
  const digest = createHash("sha256")
    .update("motd=Campfire mock server\nserver-port=25565\nmax-players=20\n")
    .digest("hex");
  await expect(dialog.getByText(digest, { exact: true })).toBeVisible();
  const input = dialog.getByLabel("Expected SHA-256 (optional)");
  await input.fill("bad");
  await expect(
    dialog.getByText("Enter a SHA-256 with 64 hexadecimal characters."),
  ).toBeVisible();
  await input.fill("0".repeat(64));
  await expect(dialog.getByText("Mismatch", { exact: true })).toBeVisible();
  await input.fill(digest.toUpperCase());
  await expect(dialog.getByText("Match", { exact: true })).toBeVisible();
  await expect(
    dialog.getByRole("button", { name: "Copy SHA-256" }),
  ).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();
  expect(requests).toEqual(["checksum"]);
});
