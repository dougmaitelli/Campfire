import { test, expect, screenshot, expectPageInset } from "./fixtures";
import type { RuntimeStatus } from "../web/src/api/runtime";
import type { CatalogBackupResponse } from "../web/src/api/backups";
import { BackupState, WorkPhase } from "../web/src/contracts/domains";
import { login, mockServerStatus, openScreen } from "./screens";

test("backup creation stays in Backups and restore measurements survive tab changes without treating bytes as a commit", async ({
  page,
}) => {
  await login(page);
  const now = await page.evaluate(() => Date.now());
  await page.clock.install({ time: new Date(now) });
  const base = (await (
    await page.request.get("/api/v1/servers/survival/status")
  ).json()) as RuntimeStatus;
  let operation = "backup";
  let state = "running";
  let progress = {
    phase: "archiving",
    input_bytes: 10485760,
    output_bytes: 1048576,
    input_total: 0,
    entries: 42,
    updated_at: new Date(now).toISOString(),
  };
  const status = () => ({
    ...base,
    operation_id: `measured-${operation}`,
    operation,
    operation_state: state,
    busy: state === "running",
    file_system_busy: state === "running",
    progress:
      state === "running"
        ? operation === "backup"
          ? "Creating backup"
          : "Restoring backup"
        : "Failed",
    error:
      state === "failed"
        ? operation === "backup"
          ? "Archive publication failed"
          : "Restore validation failed"
        : "",
    work_progress: progress,
  });
  await mockServerStatus(page, "survival", status);
  await page.route("**/api/v1/servers/survival/status", (route) =>
    route.fulfill({ json: status() }),
  );
  await openScreen(page, "servers", "Servers");
  await expect(
    page.getByRole("group", { name: "Creating archive", exact: true }),
  ).toBeVisible();
  await page.goto("/#servers/survival/backups");
  let group = page.getByRole("group", {
    name: "Creating archive",
    exact: true,
  });
  const backups = page.getByRole("region", { name: "Survival backups" });
  await expect(
    backups.getByRole("group", { name: "Creating archive" }),
  ).toBeVisible();
  await expect(group.getByRole("progressbar")).not.toHaveAttribute("value");
  await expectPageInset(page, backups.locator(".operation-feedback"));
  await screenshot(page, "backup-progress.png", group);
  await page.setViewportSize({ width: 390, height: 844 });
  await expectPageInset(page, backups.locator(".operation-feedback"));
  await group.evaluate((element) =>
    element.scrollIntoView({ block: "center" }),
  );
  await screenshot(page, "backup-progress-mobile.png", group);
  for (const tab of ["activity", "console", "files"]) {
    await page.goto(`/#servers/survival/${tab}`);
    await expect(backups).toBeHidden();
    await expect(group).toHaveCount(0);
    await expect(page.getByText("Backup in progress.")).toHaveCount(0);
  }
  state = "failed";
  await page.goto("/#servers/survival/backups");
  const archiveFailure = backups
    .getByRole("alert")
    .filter({ hasText: "Archive publication failed." });
  await expect(archiveFailure).toContainText("Backup failed.");
  await expectPageInset(page, archiveFailure);
  await expect(group).toHaveCount(0);
  await page.goto("/#servers/survival/console");
  await expect(backups).toBeHidden();
  await expect(page.getByText(/Archive publication failed/)).toHaveCount(0);
  await page.goto("/#servers/survival/backups");
  await archiveFailure
    .getByRole("button", { name: "Dismiss operation message" })
    .click();
  await page.clock.fastForward(6000);
  await expect(archiveFailure).toHaveCount(0);
  await page.goto("/#servers/survival/files");
  await expect(backups).toBeHidden();
  await page.goto("/#servers/survival/backups");
  await expect(backups.getByRole("table")).toBeVisible();
  await expect(archiveFailure).toHaveCount(0);

  operation = "restore";
  state = "running";
  progress = {
    ...progress,
    phase: "extracting",
    input_bytes: 1048576,
    input_total: 1048576,
    output_bytes: 10485760,
    updated_at: new Date(now).toISOString(),
  };
  group = page.getByRole("group", {
    name: "Extracting and validating archive",
    exact: true,
  });
  for (const tab of ["console", "files", "backups", "activity"]) {
    await page.goto(`/#servers/survival/${tab}`);
    await expect(
      page
        .getByRole("navigation", { name: "Server operations" })
        .locator("[aria-current=page]"),
    ).toHaveAttribute("href", `#servers/survival/${tab}`);
    await expect(group).toBeVisible();
    await expectPageInset(page, page.locator(".operation-feedback"));
    const box = await group.boundingBox();
    expect(box!.y + box!.height).toBeLessThanOrEqual(
      (await page
        .getByRole("navigation", { name: "Server operations" })
        .boundingBox())!.y,
    );
  }
  await expect(group).toContainText(
    "Measured total reached; the operation is still in progress.",
  );
  await page.clock.runFor(35000);
  await expect(group).toContainText("No recent measurements");
  await expect(group.getByRole("progressbar")).toHaveCount(0);
  state = "failed";
  const failure = page
    .getByRole("alert")
    .filter({ hasText: "Restore validation failed" });
  await expect(failure).toBeVisible();
  await expect(group).toHaveCount(0);
  await page.goto("/#servers/survival/backups");
  await expect(backups).toBeVisible();
  await expect(failure).toBeVisible();
  await expect(backups.getByText(/Restore validation failed/)).toHaveCount(0);
});

test("catalog polling replaces synchronization measurements across navigation", async ({
  page,
}) => {
  await login(page);
  let input = 1024;
  await page.route("**/api/v1/backups", async (route) => {
    const response = await route.fetch();
    const rows = (await response.json()) as CatalogBackupResponse[];
    const first = rows[0];
    if (!first) throw new Error("Missing backup fixture");
    rows[0] = {
      ...first,
      state: BackupState.Syncing,
      remote: false,
      work_progress: {
        phase: WorkPhase.Uploading,
        input_bytes: input,
        input_total: 4096,
        output_bytes: 0,
        entries: 0,
        updated_at: new Date().toISOString(),
      },
    };
    await route.fulfill({ response, json: rows });
  });
  await openScreen(page, "backups", "Backups");
  let group = page.getByRole("group", {
    name: "Streaming to storage",
    exact: true,
  });
  await expect(group.getByRole("progressbar")).toHaveAttribute("value", "1024");
  input = 4096;
  await expect(group.getByRole("progressbar")).toHaveAttribute("value", "4096");
  await expect(group).toContainText(
    "Measured total reached; the operation is still in progress.",
  );
  await openScreen(page, "servers", "Servers");
  await openScreen(page, "backups", "Backups");
  group = page.getByRole("group", {
    name: "Streaming to storage",
    exact: true,
  });
  await expect(group.getByRole("progressbar")).toHaveAttribute("value", "4096");
  await expect(group).toHaveCount(1);
});

test("a user-started restore shows measurements inside its locked dialog", async ({
  page,
}) => {
  await login(page);
  const consoleErrors: string[] = [];
  page.on("console", (message) => {
    if (message.type() === "error") consoleErrors.push(message.text());
  });
  let observed: Record<string, unknown> | undefined;
  let release = false;
  const now = await page.evaluate(() => Date.now());
  await page.route("**/api/v1/servers/creative/actions", async (route) => {
    const response = await route.fetch();
    const status = (await response.json()) as RuntimeStatus;
    observed = {
      ...status,
      operation: "restore",
      operation_state: "running",
      busy: true,
      file_system_busy: true,
      work_progress: {
        phase: "extracting",
        input_bytes: 1024,
        input_total: 4096,
        output_bytes: 8192,
        entries: 12,
        updated_at: new Date(now).toISOString(),
      },
    };
    await route.fulfill({ response, json: observed });
  });
  await mockServerStatus(page, "creative", () =>
    observed && !release
      ? observed
      : {
          server_id: "creative",
          state: "stopped",
          busy: false,
          ready: false,
          file_system_busy: false,
          disk_quota_enforced: false,
        },
  );
  await page.route("**/api/v1/servers/creative/status", async (route) => {
    if (observed && !release) await route.fulfill({ json: observed });
    else await route.continue();
  });
  await page.goto("/#servers/creative/backups");
  await page
    .getByRole("row")
    .filter({ hasText: "mock-nightly.tar.gz" })
    .getByRole("button", { name: "Restore", exact: true })
    .click();
  const dialog = page.getByRole("dialog", {
    name: "Restore backup for Creative?",
    exact: true,
  });
  await dialog.getByRole("button", { name: "Restore", exact: true }).click();
  await expect(
    dialog.getByRole("group", {
      name: "Extracting and validating archive",
      exact: true,
    }),
  ).toBeVisible();
  await page.waitForResponse("**/api/v1/servers/status");
  await expect(page.locator(".work-progress")).toHaveCount(1);
  await expect(
    dialog.getByRole("button", { name: "Cancel", exact: true }),
  ).toBeDisabled();
  await expect(page.locator("p div.work-progress")).toHaveCount(0);
  // This dialog is intentionally busy, unlike the settled-page screenshot helper.
  await page.evaluate(() => document.fonts.ready);
  await expect(dialog).toHaveScreenshot([
    "crops",
    "backup-restore-progress.png",
  ]);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(dialog).toHaveScreenshot([
    "crops",
    "backup-restore-progress-mobile.png",
  ]);
  release = true;
  await expect(dialog).toHaveCount(0);
  expect(
    consoleErrors.filter((message) =>
      /cannot contain|cannot be a descendant|validateDOMNesting/.test(message),
    ),
  ).toEqual([]);
});
