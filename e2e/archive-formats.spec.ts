import { test, expect } from "./fixtures";
import {
  login,
  openFileActions,
  selectFileAction,
  openServerTab,
} from "./screens";

test("additional tar formats expose extraction with the complete suffix removed", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  const extensions = [
    "tar",
    "tar.xz",
    "tar.lz",
    "tar.bz2",
    "tar.lz4",
    "tar.zst",
    "tar.zstd",
    "TXZ",
    "tlz",
    "tbz2",
    "tzst",
  ];
  await page.locator('input[type="file"]').setInputFiles([
    ...extensions.map((extension) => ({
      name: `world.${extension}`,
      mimeType: "application/octet-stream",
      buffer: Buffer.from("fixture"),
    })),
    {
      name: "unsupported.7z",
      mimeType: "application/octet-stream",
      buffer: Buffer.from("fixture"),
    },
  ]);
  for (const extension of extensions) {
    await selectFileAction(page, `world.${extension}`, "Extract");
    const dialog = page.getByRole("dialog", {
      name: "Extract archive",
      exact: true,
    });
    await expect(
      dialog.getByRole("textbox", { name: "Destination folder", exact: true }),
    ).toHaveValue("world");
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  }
  await expect(
    (await openFileActions(page, "unsupported.7z")).getByRole("menuitem", {
      name: "Extract",
      exact: true,
    }),
  ).toHaveCount(0);
});

test("a ZIP archive restores the selected file through a real extraction conflict", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page.locator('input[type="file"]').setInputFiles({
    name: "zip-source.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("saved world"),
  });
  await page
    .getByRole("checkbox", { name: "Select zip-source.txt", exact: true })
    .check();
  await page.getByRole("button", { name: "Archive", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Archive", exact: true });
  await expect(dialog).toContainText("End the name in .tar.gz, .tgz, or .zip.");
  await dialog
    .getByRole("textbox", { name: "Archive name", exact: true })
    .fill("selected.zip");
  await dialog.getByRole("button", { name: "Archive", exact: true }).click();
  await expect(dialog).toBeHidden();
  const source = page.getByRole("button", {
    name: "zip-source.txt",
    exact: true,
  });
  await source.click();
  const editor = page.getByRole("textbox", {
    name: "/zip-source.txt",
    exact: true,
  });
  await editor.fill("changed after archiving");
  await page.getByRole("button", { name: "Save file", exact: true }).click();
  await page
    .getByRole("button", { name: "Back to files", exact: true })
    .click();
  await selectFileAction(page, "selected.zip", "Extract");
  const extraction = page.getByRole("dialog", {
    name: "Extract archive",
    exact: true,
  });
  await extraction
    .getByRole("textbox", { name: "Destination folder" })
    .fill(".");
  await extraction
    .getByRole("button", { name: "Extract", exact: true })
    .click();
  const conflict = page.getByRole("dialog", {
    name: "Resolve extraction conflict",
  });
  await expect(conflict).toContainText("zip-source.txt");
  await conflict.getByRole("radio", { name: "Overwrite", exact: true }).check();
  await conflict.getByRole("button", { name: "Continue", exact: true }).click();
  await expect(
    page.getByText(
      "Extraction results: 1 completed, 0 skipped, 0 failed, 0 not extracted.",
      { exact: true },
    ),
  ).toBeVisible();
  await source.click();
  await expect(editor).toHaveValue("saved world");
});
