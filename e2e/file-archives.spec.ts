import { readFileSync } from "node:fs";
import { test, expect } from "./fixtures";
import type { FileRequest } from "../web/src/api/files";
import { login, selectFileAction, openServerTab } from "./screens";

test("browse archive folders and return to Files without extracting", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page.locator('input[type="file"]').setInputFiles({
    name: "browse-me.tar",
    mimeType: "application/x-tar",
    buffer: readFileSync(
      new URL(
        "../backend/internal/spark/runtime/fileops/archive/testdata/valid.tar",
        import.meta.url,
      ),
    ),
  });
  await expect(
    page.getByRole("button", { name: "browse-me.tar", exact: true }),
  ).toBeEnabled();
  const requests: string[] = [];
  page.on("request", (r) => {
    if (r.method() === "POST" && r.url().endsWith("/files"))
      requests.push((r.postDataJSON() as FileRequest).operation);
  });
  await page
    .getByRole("button", { name: "browse-me.tar", exact: true })
    .click();
  const dialog = page.getByRole("dialog", {
    name: "Archive contents: browse-me.tar",
  });
  await dialog.getByRole("button", { name: "world", exact: true }).click();
  await expect(dialog.getByText("save.txt", { exact: true })).toBeVisible();
  const crumbs = dialog.getByRole("navigation", { name: "Archive directory" });
  await expect(
    crumbs.getByRole("button", { name: "world", exact: true }),
  ).toHaveAttribute("aria-current", "location");
  await crumbs
    .getByRole("button", { name: "browse-me.tar", exact: true })
    .click();
  await expect(
    crumbs.getByRole("button", { name: "world", exact: true }),
  ).toHaveCount(0);
  await expect(dialog.getByText("save.txt", { exact: true })).toHaveCount(0);
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toHaveCount(0);
  expect(requests).toEqual(["archive.browse"]);
});

test("cancelling a dispatched fresh-folder extraction reports completion as unconfirmed", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page.locator('input[type="file"]').setInputFiles({
    name: "fresh.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("archive contents"),
  });
  await selectFileAction(page, "fresh.zip", "Extract");
  const dialog = page.getByRole("dialog", {
    name: "Extract archive",
    exact: true,
  });
  let dispatched = false;
  let cancelRequests = 0;
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/v1/servers/survival/files", async (route) => {
    const input = route.request().postDataJSON() as FileRequest;
    if (input.operation === "extract.start") {
      dispatched = true;
      await held;
      await route.fulfill({ json: { server_id: "survival", path: "/fresh/" } });
      return;
    }
    if (input.operation === "extract.cancel") {
      cancelRequests++;
      await route.abort();
      return;
    }
    await route.continue();
  });
  try {
    await dialog.getByRole("button", { name: "Extract", exact: true }).click();
    await expect.poll(() => dispatched).toBe(true);
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(
      page.getByText(
        "Extraction completion could not be confirmed. Check the destination before retrying.",
        { exact: true },
      ),
    ).toBeVisible();
    await expect(
      page.getByText(
        "Extraction results: 0 completed, 0 skipped, 0 failed, 0 not extracted, 1 unconfirmed.",
        { exact: true },
      ),
    ).toBeVisible();
    await expect(
      page.getByText("Extraction finished. Check the entry results below.", {
        exact: true,
      }),
    ).toHaveCount(0);
    await page
      .getByRole("alert")
      .getByRole("button", { name: "Dismiss operation message" })
      .click();
    await expect(page.getByRole("alert")).toHaveCount(0);
    await expect(
      page.getByText(/Extraction results: .*1 unconfirmed/),
    ).toBeVisible();
    expect(cancelRequests).toBeGreaterThan(0);
  } finally {
    release();
  }
});

test("RAR extraction shows progress and allows retry after a failure", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page.locator('input[type="file"]').setInputFiles({
    name: "test-archive.RAR",
    mimeType: "application/vnd.rar",
    buffer: Buffer.from("archive contents"),
  });
  await selectFileAction(page, "test-archive.RAR", "Extract");
  const dialog = page.getByRole("dialog", {
    name: "Extract archive",
    exact: true,
  });
  const input = dialog.getByRole("textbox", {
    name: "Destination folder",
    exact: true,
  });
  await expect(input).toHaveValue("test-archive");
  let release = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  let attempts = 0;
  let refreshed = false;
  await page.route("**/api/v1/servers/survival/files", async (route) => {
    const request = route.request().postDataJSON() as FileRequest;
    if (request.operation === "extract.start") {
      expect(request.extraction?.fresh).toBe(true);
      expect(request.path).toBe("/test-archive.RAR");
      expect(request.destination).toBe("/test-archive");
      attempts++;
      if (attempts === 1) {
        await held;
        await route.fulfill({
          status: 400,
          json: { error: "Invalid archive checksum." },
        });
      } else {
        await route.fulfill({
          json: {
            server_id: "survival",
            path: "/test-archive/",
            extraction: {
              id: request.extraction!.id,
              version: 1,
              state: "completed",
              expires_at: new Date(Date.now() + 900000).toISOString(),
              pending_conflicts: 0,
              remaining_entries: 0,
              outcomes: [
                {
                  path: "test-archive.RAR",
                  destination: "test-archive",
                  status: "extracted",
                },
              ],
            },
          },
        });
      }
    } else if (request.operation === "extract.cancel") {
      await route.fulfill({
        status: 404,
        json: { error: "Extraction operation not found." },
      });
    } else {
      if (request.operation === "list") refreshed = true;
      await route.continue();
    }
  });
  try {
    await dialog.getByRole("button", { name: "Extract", exact: true }).click();
    const progress = dialog.getByRole("progressbar", {
      name: "Extracting test-archive.RAR…",
      exact: true,
    });
    await expect(progress).toBeVisible();
    await expect(progress).not.toHaveAttribute("aria-valuenow");
    await expect(input).toBeDisabled();
    await expect(
      dialog.getByRole("button", { name: "Cancel", exact: true }),
    ).toBeEnabled();
    await expect(
      dialog.getByRole("button", { name: "Close", exact: true }),
    ).toBeDisabled();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    await page.mouse.move(0, 0);
    // This screenshot intentionally captures an operation with aria-busy controls.
    await expect(dialog).toHaveScreenshot([
      "crops",
      "file-extract-progress.png",
    ]);
    await page.setViewportSize({ width: 390, height: 844 });
    release();
    await expect(progress).toHaveCount(0);
    await expect(dialog.getByRole("alert")).toHaveText(
      "Invalid archive checksum.",
    );
    await expect(input).toBeEnabled();
    await dialog.getByRole("button", { name: "Extract", exact: true }).click();
    await expect(dialog).toHaveCount(0);
    expect(attempts).toBe(2);
    expect(refreshed).toBe(true);
  } finally {
    release();
  }
});
