import {
  test,
  expect,
  screenshot,
  prepareScreenshot,
  runtimeStatus,
  seedServerIDs,
} from "./fixtures";
import { loginWithAPI } from "./auth";
import { Capability } from "../web/src/contracts/capabilities";
import type { Spark } from "../web/src/api/sparks";
import type { Page as Paginated } from "../web/src/api/pagination";
import type { ExecutionHistoryItem } from "../web/src/api/activity";
import {
  login,
  mockServerStatus,
  screens,
  openScreen,
  openUser,
  inspectServer,
  serverTabs,
  openServerTab,
  selectFileAction,
} from "./screens";

test("login validation, persistent session, and logout", async ({ page }) => {
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "Sign in", exact: true }),
  ).toBeVisible();
  await screenshot(page, "login.png");
  await page.keyboard.press("Tab");
  await expect(page.getByLabel("Username", { exact: true })).toBeFocused();
  await page.setViewportSize({ width: 375, height: 812 });
  await expect(page.getByLabel("Username", { exact: true })).toBeFocused();
  await page.setViewportSize({ width: 1400, height: 900 });
  await page.getByLabel("Password", { exact: true }).fill("incorrect-password");
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("alert")).toBeVisible();
  await page
    .getByLabel("Password", { exact: true })
    .fill("Campfire-E2E-Password1!");
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(
    page.getByRole("navigation", { name: "Main navigation" }),
  ).toBeVisible();
  await page.reload();
  await expect(
    page.getByRole("navigation", { name: "Main navigation" }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  await page.getByRole("button", { name: "Sign out", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Sign in", exact: true }),
  ).toBeVisible();
});

for (const remembered of [false, true]) {
  test(`inbox sign-in uses the ${remembered ? "remembered" : "standard"} device lifetime`, async ({
    page,
    context,
  }) => {
    await page.goto("/#notifications");
    const choice = page.getByRole("checkbox", {
      name: "Stay signed in on this device",
    });
    await expect(choice).not.toBeChecked();
    if (remembered) await choice.check();
    await page
      .getByLabel("Password", { exact: true })
      .fill("Campfire-E2E-Password1!");
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    const inbox = page.getByRole("heading", {
      name: "Notifications",
      exact: true,
      level: 1,
    });
    await expect(inbox).toBeVisible();
    const cookie = (await context.cookies()).find(
      (c) => c.name === "campfire_session",
    );
    expect(cookie?.httpOnly).toBe(true);
    const hoursLeft = ((cookie?.expires ?? 0) - Date.now() / 1000) / 3600;
    expect(hoursLeft).toBeCloseTo(remembered ? 30 * 24 : 12, 1);
    await page.reload();
    await expect(inbox).toBeVisible();
  });
}

for (const [id, heading] of screens) {
  test(`${heading} page`, async ({ page }) => {
    if (id === "audit") {
      // Omit the login's wall-clock audit record from both snapshots.
      await loginWithAPI(page.request);
      await expect(
        await page.request.post("/__test/reset?keep_session=true", {
          headers: { "X-Campfire-E2E": "reset" },
        }),
      ).toBeOK();
      await page.goto("/");
    } else {
      await login(page);
    }
    await openScreen(page, id, heading);
    await screenshot(page, `${id}.png`);
    // The publishing flow covers the populated mobile status list.
    if (id === "statusPages") return;
    await page.setViewportSize({ width: 390, height: 844 });
    await screenshot(page, `${id}-mobile.png`);
  });
}

for (const screen of ["overview", "server"] as const) {
  test(`${screen} start action shows progress until the server is ready`, async ({
    page,
  }) => {
    await page.clock.install({ time: new Date("2026-10-22T12:00:00Z") });
    await login(page);
    if (screen === "server") await page.goto("/#servers/creative/console");
    let state = "stopped";
    const status = () => ({
      server_id: seedServerIDs.creative,
      state,
      ready: state === "running",
      busy: state === "starting",
      file_system_busy: false,
      disk_quota_enforced: true,
      operation_id: "test-start",
      operation: "start",
      operation_state: state === "starting" ? "running" : "succeeded",
    });
    await mockServerStatus(page, seedServerIDs.creative, status);
    await page.route("**/api/v1/servers/creative/actions", (route) => {
      expect(route.request().postDataJSON().action).toBe("start");
      state = "starting";
      return route.fulfill({ status: 202, json: status() });
    });
    const start = page.getByRole("button", {
      name: screen === "overview" ? "Start Creative" : "Start",
      exact: true,
    });
    const stateLabel =
      screen === "overview"
        ? page
            .getByRole("row")
            .filter({ hasText: "Creative" })
            .locator(".server-state")
        : page.locator(".page-header .server-state");
    await expect(start).toBeEnabled();
    await start.click();
    await expect(start).toBeDisabled();
    await expect(stateLabel).toContainText("Starting");
    if (screen === "server") {
      const feedback = page.locator(".operation-feedback");
      await expect(feedback).toContainText("Server start in progress.");
      // The start button is deliberately busy until the next status poll.
      await expect(feedback).toHaveScreenshot(["crops", "server-starting.png"]);
    }
    state = "running";
    await page.clock.fastForward(3000);
    await expect(stateLabel).toContainText("Running");
    await expect(
      page.getByRole("button", {
        name: screen === "overview" ? "Stop Creative" : "Stop",
        exact: true,
      }),
    ).toBeEnabled();
  });
}

for (const [id, heading] of [
  ["servers", "Servers"],
  ["dashboard", "Overview"],
] as const) {
  test(`${heading} server rows can restart a running server`, async ({
    page,
  }) => {
    await login(page);
    await openScreen(page, id, heading);
    const restart = page.getByRole("button", {
      name: "Restart Survival",
      exact: true,
    });
    await expect(restart).toBeEnabled();
    await expect(
      page.getByRole("button", { name: "Restart Creative", exact: true }),
    ).toBeDisabled();
    const response = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/v1/servers/survival/actions") &&
        response.request().method() === "POST" &&
        response.request().postDataJSON().action === "restart",
    );
    await restart.click();
    expect((await response).ok()).toBeTruthy();
    await expect(page).toHaveURL(new RegExp(`#${id}$`));
  });
}

for (const [tab, label] of serverTabs) {
  test(`server ${label.toLowerCase()} screen`, async ({ page }) => {
    await login(page);
    await openServerTab(page, tab, label);
    if (tab === "console") {
      await page.setViewportSize({ width: 1400, height: 1200 });
      // Wait for the rendered rows, not just the screen-reader buffer.
      const rows = page.locator(".xterm-rows");
      await expect(rows).toContainText("Saved the game");
    }
    await screenshot(page, `server-${tab}.png`);
  });
}

test("resource usage and uptime history are available only on the Console tab", async ({
  page,
}) => {
  const to = Math.floor(new Date("2026-10-22T12:00:00Z").getTime() / 1000);
  await page.route("**/api/v1/servers/survival/availability/history", (route) =>
    route.fulfill({
      json: {
        from: to - 86400,
        to,
        interval: 300,
        points: Array.from({ length: 288 }, (_, i) => ({
          online_seconds: i < 36 ? 0 : 300,
          offline_seconds: i >= 18 && i < 36 ? 300 : 0,
        })),
      },
    }),
  );
  const history = {
    from: to - 3600,
    to,
    interval_seconds: 300,
    samples: Array.from({ length: 13 }, (_, index) => ({
      collected_at: to - 3600 + index * 300,
      cpu_limit: 2,
      usage: {
        cpu_percent:
          index === 5
            ? null
            : [30, 55, 45, 90, 120, 0, 80, 100, 70, 110, 130, 100, 125][index],
        memory_bytes: index === 5 ? null : (768 + index * 64) * 1048576,
      },
    })),
  };
  await page.route("**/api/v1/servers/survival/metrics/history?*", (route) =>
    route.fulfill({ json: history }),
  );
  await login(page);
  await openServerTab(page, "console", "Console");
  const cpu = page.getByRole("region", { name: "CPU", exact: true });
  const memory = page.getByRole("region", { name: "Memory", exact: true });
  await expect(
    cpu.getByRole("img", { name: "CPU usage history" }),
  ).toBeVisible();
  await expect(cpu).toContainText("62.5%");
  await expect(
    memory.getByRole("img", { name: "Memory usage history" }),
  ).toBeVisible();
  await expect(memory).toContainText("1.5 GiB");
  const uptime = page.getByRole("region", { name: "Uptime history" });
  await expect(uptime).toContainText("Online: 87.5%");
  const usage = page.getByRole("meter", {
    name: "CPU usage against allocation",
  });
  await expect(usage).toBeVisible();
  const tabs = page.getByRole("navigation", { name: "Server operations" });
  await expect(uptime).toHaveScreenshot([
    "crops",
    "console-uptime-history.png",
  ]);
  await expect(page.locator(".resource-graphs")).toHaveScreenshot([
    "crops",
    "server-resource-graphs.png",
  ]);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.locator(".page-header .server-state")).toContainText(
    "Running",
  );
  await tabs.scrollIntoViewIfNeeded();
  await screenshot(page, "server-console-mobile.png");
  for (const width of [390, 1400]) {
    await page.setViewportSize({ width, height: 844 });
    for (const name of ["Files", "Backups", "Activity"]) {
      const link = tabs.getByRole("link", { name, exact: true });
      await link.click();
      await expect(link).toHaveAttribute("aria-current", "page");
      await expect(page.getByRole("table")).toBeVisible();
      await expect(usage).toHaveCount(0);
      await expect(cpu).toHaveCount(0);
      await expect(uptime).toHaveCount(0);
    }
    await tabs.getByRole("link", { name: "Console", exact: true }).click();
    await expect(usage).toBeVisible();
    await expect(
      cpu.getByRole("img", { name: "CPU usage history" }),
    ).toBeVisible();
  }
});

test("console history handles missing samples and failed requests", async ({
  page,
}) => {
  const to = Math.floor(new Date("2026-10-22T12:00:00Z").getTime() / 1000);
  await page.route("**/api/v1/servers/survival/metrics/history?*", (route) =>
    route.fulfill({
      json: {
        from: to - 3600,
        to,
        interval_seconds: 300,
        samples: [
          {
            collected_at: to,
            usage: { cpu_percent: null, memory_bytes: null },
          },
        ],
      },
    }),
  );
  await login(page);
  await openServerTab(page, "console", "Console");
  await expect(
    page.getByText(
      "No samples yet. History will appear as measurements arrive.",
    ),
  ).toHaveCount(2);
  await page.route("**/api/v1/servers/survival/metrics/history?*", (route) =>
    route.fulfill({
      status: 408,
      json: { error: "History request timed out." },
    }),
  );
  await page.reload();
  await expect(
    page.getByRole("status").filter({ hasText: "History request timed out." }),
  ).toBeVisible();
  await expect(
    page.getByRole("combobox", { name: "Command", exact: true }),
  ).toBeVisible();
});

test("Spark resource readings remain available across navigation", async ({
  page,
}) => {
  await login(page);
  await page.goto("/#sparks");
  const readings = page.locator(".sparks-table .resource-readings").first();
  await expect(readings.locator(".usage-reading")).toHaveCount(3);
  await openScreen(page, "servers", "Servers");
  await openScreen(page, "sparks", "Sparks");
  await expect(readings.locator(".usage-reading")).toHaveCount(3);
  await expect(
    page.getByRole("heading", { level: 1, name: "Sparks", exact: true }),
  ).toBeVisible();
});

test("console snippet selection and history never send implicitly", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  const command = page.getByRole("combobox", { name: "Command", exact: true });
  const sent: string[] = [];
  page.on("request", (r) => {
    if (r.method() === "POST" && new URL(r.url()).pathname.endsWith("/console"))
      sent.push(r.postDataJSON().command);
  });
  await command.fill("say hello");
  await expect(page.getByRole("option").last()).toHaveText(
    "Save command as snippet",
  );
  const field = await page.locator(".server-terminal-input").boundingBox();
  const menu = await page
    .getByRole("listbox", { name: "Saved snippets" })
    .boundingBox();
  expect(menu?.x).toBeCloseTo(field!.x, 0);
  expect(menu?.width).toBeCloseTo(field!.width, 0);
  await page.getByRole("option", { name: "Save command as snippet" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Snippet name").fill("Greeting");
  await dialog.getByRole("button", { name: "Save command as snippet" }).click();
  await expect(dialog).toHaveCount(0);
  await page.reload();
  await page.getByRole("button", { name: "Saved snippets" }).click();
  await expect(page.getByRole("option", { name: /Greeting/ })).toBeVisible();
  await expect(
    page.getByRole("option", { name: "Save command as snippet" }),
  ).toHaveCount(0);
  await command.fill("   ");
  await page.getByRole("button", { name: "Saved snippets" }).click();
  await expect(page.getByRole("option", { name: /Greeting/ })).toBeVisible();
  await expect(
    page.getByRole("option", { name: "Save command as snippet" }),
  ).toHaveCount(0);
  await command.fill("gree");
  await command.press("ArrowDown");
  await command.press("Tab");
  await expect(command).toHaveValue("say hello");
  expect(sent).toEqual([]);
  await command.press("Enter");
  await expect(command).toHaveValue("");
  await command.press("ArrowUp");
  await expect(command).toHaveValue("say hello");
  await command.fill("");
  await page.getByRole("button", { name: "Command history" }).click();
  const row = dialog.getByRole("row").filter({ hasText: "say hello" }).first();
  await expect(row).toContainText("admin");
  await expect(dialog.getByRole("columnheader")).toHaveCount(3);
  await row.click();
  await expect(command).toHaveValue("say hello");
  expect(sent).toEqual(["say hello"]);
  await command.fill("gree");
  await expect(page.getByRole("option", { name: /Greeting/ })).toBeVisible();
  await command.press("Enter");
  await expect(command).toHaveValue("");
  expect(sent).toEqual(["say hello", "gree"]);
});

test("shared snippets refresh on reopen and deleting an alias preserves the other name", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  const other = await page.context().newPage();
  await other.goto(page.url());
  const command = (p: typeof page) =>
    p.getByRole("combobox", { name: "Command", exact: true });
  const browse = (p: typeof page) =>
    p.getByRole("button", { name: "Saved snippets" }).click();
  const save = async (p: typeof page, name: string) => {
    await p.getByRole("option", { name: "Save command as snippet" }).click();
    const dlg = p.getByRole("dialog");
    await dlg.getByLabel("Snippet name").fill(name);
    await dlg.getByRole("button", { name: "Save command as snippet" }).click();
    await expect(dlg).toHaveCount(0);
  };
  // Hold the initial, empty list until after the write and its refresh.
  let release!: () => void;
  const gate = new Promise<void>((r) => {
    release = r;
  });
  let captured!: () => void;
  const snapshot = new Promise<void>((r) => {
    captured = r;
  });
  await page.route(
    "**/console/snippets",
    async (route) => {
      const response = await route.fetch();
      captured();
      await gate;
      await route.fulfill({
        response,
        headers: { ...response.headers(), "x-test-snapshot": "old" },
      });
    },
    { times: 1 },
  );
  const oldResponse = page.waitForResponse(
    (r) => r.headers()["x-test-snapshot"] === "old",
  );
  await command(page).fill("list");
  await snapshot;
  try {
    await save(page, "Alias A");
    await browse(page);
    await expect(
      page.getByRole("option", { name: /Alias A/ }).first(),
    ).toBeVisible();
  } finally {
    release();
  }
  await (await oldResponse).finished();
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
  await expect(
    page.getByRole("option", { name: "list · Alias A", exact: true }),
  ).toBeVisible();
  await command(page).press("Escape");
  await command(other).fill("list");
  await save(other, "Alias B");
  await command(page).fill("");
  await browse(page);
  await page
    .getByRole("option", { name: "list · Alias B", exact: true })
    .hover();
  await page
    .getByRole("button", { name: "Delete snippet: Alias B", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Delete", exact: true })
    .click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(command(page)).toHaveValue("");
  await browse(other);
  await expect(
    other.getByRole("option", { name: "list · Alias B", exact: true }),
  ).toHaveCount(0);
  await expect(
    other.getByRole("option", { name: "list · Alias A", exact: true }),
  ).toBeVisible();
});

test("console commands arrive in the live log stream", async ({ page }) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  await page
    .getByRole("combobox", { name: "Command", exact: true })
    .fill("say console-stream-check");
  await expect(
    page.getByRole("combobox", { name: "Command", exact: true }),
  ).toBeFocused();
  await page.getByRole("button", { name: "Send command", exact: true }).click();
  await expect(
    page.getByRole("region", { name: "Console output", exact: true }),
  ).toContainText("say console-stream-check");
});

test("console search supports toolbar controls and keyboard navigation", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  const command = page.getByRole("combobox", { name: "Command", exact: true });
  await command.fill("say search-probe one");
  await page.getByRole("button", { name: "Send command", exact: true }).click();
  await expect(
    page.getByRole("region", { name: "Console output", exact: true }),
  ).toContainText("say search-probe one");
  const toolbar = page.locator(".server-terminal-toolbar");
  await page.setViewportSize({ width: 1400, height: 1100 });
  await command.focus();
  await page.keyboard.press("Control+f");
  const search = page.getByRole("textbox", {
    name: "Search console",
    exact: true,
  });
  await expect(search).toBeFocused();
  await search.fill("no-such-console-output");
  await expect(page.getByText("No matches", { exact: true })).toBeVisible();
  await search.fill("search-probe");
  await expect(page.getByText("No matches", { exact: true })).toHaveCount(0);
  const count = page.locator(".server-terminal-search-status [role=status]");
  await expect(count).toHaveText("1 / 1");
  await prepareScreenshot(page);
  await expect(toolbar).toHaveScreenshot([
    "crops",
    "console-toolbar-search.png",
  ]);
  await page.getByRole("button", { name: "Previous", exact: true }).click();
  await page.getByRole("button", { name: "Next", exact: true }).click();
  await search.press("Enter");
  await search.press("Shift+Enter");
  await page.setViewportSize({ width: 390, height: 844 });
  await prepareScreenshot(page);
  await expect(toolbar).toHaveScreenshot([
    "crops",
    "console-toolbar-search-mobile.png",
  ]);
  await command.fill("say search-probe two");
  await page.getByRole("button", { name: "Send command", exact: true }).click();
  await expect(count).toHaveText(/^[12] \/ 2$/);
  const beforeNext = await count.innerText();
  await page.getByRole("button", { name: "Next", exact: true }).click();
  await expect(count).toHaveText(beforeNext === "1 / 2" ? "2 / 2" : "1 / 2");
  await page.getByRole("button", { name: "Previous", exact: true }).click();
  await expect(count).toHaveText(beforeNext);
  await search.press("Escape");
  await expect(page.getByRole("search")).toHaveCount(0);
  await expect(command).toBeVisible();
  await page
    .getByRole("button", { name: "Search console", exact: true })
    .click();
  await expect(search).toBeFocused();
  await page.getByRole("button", { name: "Close search", exact: true }).click();
  await expect(page.getByRole("search")).toHaveCount(0);
});

test("binary file rows remain selectable and downloadable without opening the editor", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  const actions = page.locator(".file-selection-bar");
  const row = page.getByRole("row").filter({ hasText: "server.jar" });
  await expect(
    row.getByRole("cell", { name: "JAR", exact: true }),
  ).toBeVisible();
  await expect(
    row.getByRole("button", { name: "server.jar", exact: true }),
  ).toBeDisabled();
  await row.getByRole("cell", { name: "JAR", exact: true }).click();
  await expect(
    page.getByRole("textbox", { name: "/server.jar", exact: true }),
  ).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
  await row.getByRole("checkbox").check();
  const download = page.waitForEvent("download");
  await selectFileAction(page, "server.jar", "Download");
  expect((await download).suggestedFilename()).toBe("server.jar");
  await page.setViewportSize({ width: 1000, height: 1000 });
  await prepareScreenshot(page);
  await expect(page.locator(".file-list")).toHaveScreenshot([
    "crops",
    "file-rows-compact.png",
  ]);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(row.getByRole("checkbox")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "server.properties", exact: true }),
  ).toBeEnabled();
  await expect(actions).toHaveScreenshot(["crops", "file-actions-mobile.png"]);
  await row.getByRole("checkbox").uncheck();
  await expect(actions.getByRole("button", { disabled: false })).toHaveCount(0);
  await page.setViewportSize({ width: 1000, height: 900 });
  await expect(actions).toHaveScreenshot(["crops", "file-actions-narrow.png"]);
});

test("server file edits persist after reopening", async ({ page }) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page
    .getByRole("button", { name: "server.properties", exact: true })
    .click();
  await page
    .getByRole("textbox", { name: "/server.properties", exact: true })
    .fill("motd=Updated community server\n");
  const editor = page.locator(".server-file-browser");
  await expect(
    editor.getByText("Unsaved changes", { exact: true }),
  ).toBeVisible();
  await prepareScreenshot(page);
  await expect(editor).toHaveScreenshot(["crops", "file-editor-dirty.png"]);
  await page.getByRole("button", { name: "Save file", exact: true }).click();
  await page.reload();
  await page
    .getByRole("button", { name: "server.properties", exact: true })
    .click();
  await expect(
    page.getByRole("textbox", { name: "/server.properties", exact: true }),
  ).toHaveValue("motd=Updated community server\n");
});

test("file paths use the server data root and move defaults follow navigation", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  const move = page.getByRole("button", { name: "Move", exact: true });
  const dialog = page.getByRole("dialog", {
    name: "Move selected items",
    exact: true,
  });
  const destination = dialog.getByRole("textbox", {
    name: "Destination folder",
    exact: true,
  });
  await page
    .getByRole("checkbox", { name: "Select server.properties", exact: true })
    .check();
  await move.click();
  await expect(destination).toHaveValue("/");
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("button", { name: "config", exact: true }).click();
  await page
    .getByRole("checkbox", { name: "Select permissions.json", exact: true })
    .check();
  await move.click();
  await expect(destination).toHaveValue("/config/");
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("button", { name: "fabric", exact: true }).click();
  await page
    .getByRole("checkbox", { name: "Select settings.json", exact: true })
    .check();
  await move.click();
  await expect(destination).toHaveValue("/config/fabric/");
  await prepareScreenshot(page);
  await expect(dialog).toHaveScreenshot(["crops", "file-move-dialog.png"]);
  await dialog.getByRole("button", { name: "Move", exact: true }).click();
  await expect(dialog.getByRole("alert")).toContainText("different");
  await destination.fill("/mods/");
  await dialog.getByRole("button", { name: "Move", exact: true }).click();
  await expect(dialog).not.toBeVisible();
  const emptyFolder = page.getByText("This folder is empty.", { exact: true });
  await expect(emptyFolder).toBeVisible();
  await screenshot(
    page,
    "file-empty-folder.png",
    page.locator(".server-file-browser"),
  );
  await page.getByRole("button", { name: "Server data", exact: true }).click();
  await page.getByRole("button", { name: "mods", exact: true }).click();
  await page
    .getByRole("button", { name: "settings.json", exact: true })
    .click();
  await expect(
    page.getByRole("textbox", { name: "/mods/settings.json", exact: true }),
  ).toHaveValue(/maxViewDistance/);
});

test("folder moves reject descendants and preserve nested file paths", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page
    .getByRole("checkbox", { name: "Select config", exact: true })
    .check();
  await page.getByRole("button", { name: "Move", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: "Move selected items",
    exact: true,
  });
  const destination = dialog.getByRole("textbox", {
    name: "Destination folder",
    exact: true,
  });
  await destination.fill("/config/fabric/");
  await dialog.getByRole("button", { name: "Move", exact: true }).click();
  await expect(dialog.getByRole("alert")).toBeVisible();
  await destination.fill("/world/");
  await dialog.getByRole("button", { name: "Move", exact: true }).click();
  await expect(dialog).not.toBeVisible();
  for (const name of ["world", "config", "fabric", "settings.json"])
    await page.getByRole("button", { name, exact: true }).click();
  await expect(
    page.getByRole("textbox", {
      name: "/world/config/fabric/settings.json",
      exact: true,
    }),
  ).toBeVisible();
});

test("file permissions can be changed and persist after reloading", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  const permissions = page.getByRole("button", {
    name: "Permissions",
    exact: true,
  });
  await expect(permissions).toBeDisabled();
  for (const name of ["server.properties", "eula.txt", "config"]) {
    await page
      .getByRole("checkbox", { name: `Select ${name}`, exact: true })
      .check();
  }
  await page.getByRole("button", { name: "Permissions", exact: true }).click();
  await expect(
    page.getByLabel("Permissions (octal)", { exact: true }),
  ).toHaveValue("");
  await page.getByLabel("Permissions (octal)", { exact: true }).fill("755");
  await page
    .getByRole("button", { name: "Save permissions", exact: true })
    .click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.reload();
  for (const name of ["server.properties", "eula.txt", "config"]) {
    const selected = page.getByRole("checkbox", {
      name: `Select ${name}`,
      exact: true,
    });
    await selected.check();
    await permissions.click();
    await expect(
      page.getByLabel("Permissions (octal)", { exact: true }),
    ).toHaveValue("755");
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    await selected.uncheck();
  }
});

test("user edits persist through the real API", async ({ page }) => {
  await login(page);
  await openUser(page);
  await expect(
    page
      .getByRole("dialog")
      .getByLabel("New password (optional)", { exact: true }),
  ).toBeVisible();
  await screenshot(page, "user-drawer.png", page.getByRole("dialog"));
  await page
    .getByRole("dialog")
    .getByLabel("Name (optional)", { exact: true })
    .fill("Alex Updated");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Save user", exact: true })
    .click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await page.reload();
  await expect(
    page.getByRole("button", { name: "Edit user Alex Updated", exact: true }),
  ).toBeVisible();
});

test("user editing hides passwords when local login is disabled and still saves profile changes", async ({
  page,
}) => {
  await login(page);
  await page.route("**/api/v1/auth/session", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: {
        ...(await response.json()),
        local_login: false,
        login_providers: [
          {
            id: "oidc",
            name: "OpenID Connect",
            linked: false,
            auto_link_email: false,
          },
        ],
      },
    });
  });
  await page.reload();
  await openUser(page);
  const drawer = page.getByRole("dialog", { name: "Edit user", exact: true });
  await expect(drawer.locator('input[type="password"]')).toHaveCount(0);
  await expect(drawer.getByText(/At least 15 characters/)).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "user-drawer-oidc-mobile.png", drawer);
  await drawer
    .getByLabel("Name (optional)", { exact: true })
    .fill("Updated profile");
  const submitted = page.waitForRequest(
    (request) =>
      request.method() === "PATCH" &&
      /\/api\/v1\/users\/\d+$/.test(new URL(request.url()).pathname),
  );
  await drawer.getByRole("button", { name: "Save user", exact: true }).click();
  expect((await submitted).postDataJSON()).toEqual({
    name: "Updated profile",
  });
  await expect(drawer).toHaveCount(0);
  await page.reload();
  await expect(
    page.getByRole("button", {
      name: "Edit user Updated profile",
      exact: true,
    }),
  ).toBeVisible();
});

test("nested drawers hand off the backdrop without fading it in again", async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await login(page);
  await inspectServer(page);
  const dialogs = page.locator("dialog:modal");
  const backdrops = () =>
    dialogs.evaluateAll((elements) =>
      elements.map((element) => {
        const style = getComputedStyle(element, "::backdrop");
        return [style.backgroundColor, style.backdropFilter];
      }),
    );
  const clear = ["rgba(0, 0, 0, 0)", "none"];
  await expect(dialogs).toHaveCount(1);
  const [scrim] = await backdrops();
  expect(scrim).not.toEqual(clear);
  await dialogs.getByRole("link", { name: "Europe", exact: true }).click();
  await expect.poll(backdrops).toEqual([clear, scrim]);
  // Checking animation-name catches a flash even if the entrance has already finished.
  const incoming = await dialogs.last().evaluate((element) => {
    const style = getComputedStyle(element, "::backdrop");
    return { animation: style.animationName, opacity: style.opacity };
  });
  expect(incoming).toEqual({ animation: "none", opacity: "1" });
  await page.keyboard.press("Escape");
  await expect.poll(backdrops).toEqual([scrim]);
});

test("resource inspection keeps the current page and supports nested drawers", async ({
  page,
}) => {
  await login(page);
  await inspectServer(page);
  await expect(page).toHaveURL(/#schedules$/);
  await expect(
    page.getByRole("dialog").getByText("4 GiB", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("dialog").getByText("20 GiB", { exact: true }),
  ).toBeVisible();
  const variable = page
    .getByRole("dialog")
    .locator(".details-list > div")
    .filter({ has: page.getByText("ENABLE_COMMAND_BLOCKS", { exact: true }) });
  await variable.scrollIntoViewIfNeeded();
  await screenshot(page, "server-inspection.png", page.getByRole("dialog"));
  await page.setViewportSize({ width: 390, height: 844 });
  await variable.scrollIntoViewIfNeeded();
  await expect(variable).toBeVisible();
  await page.getByRole("dialog").evaluate((element) => element.scrollTo(0, 0));
  await screenshot(
    page,
    "server-inspection-mobile.png",
    page.getByRole("dialog"),
  );
  await page.setViewportSize({ width: 1400, height: 900 });
  await page
    .getByRole("dialog")
    .getByRole("link", { name: "Europe", exact: true })
    .click();
  await expect(page.locator("dialog[open]")).toHaveCount(2);
  await expect(
    page.getByRole("dialog").last().getByText("32 GiB", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("dialog").last().getByText("400 GiB", { exact: true }),
  ).toBeVisible();
  await expect(page).toHaveURL(/#schedules$/);
  await page
    .locator("dialog[open]")
    .last()
    .getByRole("button", { name: "Close", exact: true })
    .first()
    .click();
  await expect(page.locator("dialog[open]")).toHaveCount(1);
  await page
    .getByRole("dialog")
    .getByRole("link", { name: "Open console for Survival", exact: true })
    .click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page).toHaveURL(/#servers\/survival\/console$/);
  await expect(
    page.getByRole("region", { name: "Console output", exact: true }),
  ).toContainText("Saved the game");

  for (const [screen, heading, resource] of [
    ["schedules", "Schedules", "Survival"],
    ["sparks", "Sparks", "Europe"],
  ] as const) {
    await openScreen(page, screen, heading);
    if (screen === "schedules")
      await page
        .getByRole("link", { name: "Survival", exact: true })
        .first()
        .click();
    else
      await page
        .getByRole("button", {
          name: `View details for ${resource}`,
          exact: true,
        })
        .click();
    const dialog = page.getByRole("dialog");
    await expect(
      dialog.getByRole("heading", {
        level: 2,
        name: screen === "schedules" ? "Server" : new RegExp(resource),
      }),
    ).toBeVisible();
    await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
    await page.setViewportSize({ width: 390, height: 844 });
    if (screen === "schedules") {
      await page.setViewportSize({ width: 320, height: 844 });
      const consoleLink = dialog.getByRole("link", {
        name: "Open console for Survival",
        exact: true,
      });
      await expect(consoleLink).toHaveAttribute(
        "href",
        "#servers/survival/console",
      );
      await expect(
        dialog.getByRole("button", { name: "Edit server", exact: true }),
      ).toHaveCount(0);
      await consoleLink.focus();
      await page.keyboard.press("Enter");
      await expect(dialog).toHaveCount(0);
      await expect(page).toHaveURL(/#servers\/survival\/console$/);
      await expect(
        page.getByRole("region", { name: "Console output", exact: true }),
      ).toContainText("Saved the game");
      continue;
    }
    await dialog
      .getByRole("button", { name: "Close", exact: true })
      .first()
      .click();
    await expect(dialog).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`#${screen}$`));
  }
});

test("Spark updates to the panel build and can force update that same build", async ({
  page,
}) => {
  await login(page);
  const detailPath = "/api/v1/sparks/mock-europe";
  const updatePath = `${detailPath}/update`;
  const installs: unknown[] = [];
  let enrollments = 0;
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (path === updatePath && request.method() === "POST")
      installs.push(request.postDataJSON());
    if (path.endsWith("/enrollment")) enrollments++;
  });
  await openScreen(page, "sparks", "Sparks");
  const europe = page.getByRole("row").filter({
    has: page.getByRole("button", { name: "View details for Europe" }),
  });
  await expect(europe.getByTitle("Connected - v1.0.0")).toBeVisible();
  await europe.getByRole("button", { name: "Update", exact: true }).click();
  const update = page.getByRole("dialog", {
    name: "Update Europe?",
    exact: true,
  });
  await expect(update).toContainText("Install Spark v1.1.0");
  const [updated] = await Promise.all([
    page.waitForResponse(`**${updatePath}`),
    update.getByRole("button", { name: "Update", exact: true }).click(),
  ]);
  expect(updated.status()).toBe(202);
  expect(await updated.json()).toEqual({ version: "v1.1.0" });
  expect(installs).toEqual([{ version: "v1.1.0" }]);
  await expect(europe.getByTitle("Connected - v1.1.0")).toBeVisible();
  await expect(
    europe.getByRole("button", { name: "Update", exact: true }),
  ).toHaveCount(0);
  await europe.getByRole("button", { name: "View details for Europe" }).click();
  const details = page.getByRole("dialog");
  const actions = details.getByRole("button", { name: "Actions", exact: true });
  await actions.click();
  const action = details.getByRole("menuitem", {
    name: "Force update",
    exact: true,
  });
  await expect(
    details.getByRole("menuitem", { name: "Update", exact: true }),
  ).toHaveCount(0);
  await action.click();
  const reinstall = page.getByRole("dialog", {
    name: "Force update Spark · Europe?",
    exact: true,
  });
  await expect(reinstall).toContainText("Install Spark v1.1.0");
  await expect(reinstall).toContainText(
    "credentials, configuration, game files, and backups are preserved",
  );
  await expect(reinstall).toContainText("game containers keep running");
  await expect(reinstall).toContainText(
    "Finish active server operations, uploads, and transfers first.",
  );
  await page.setViewportSize({ width: 390, height: 844 });
  await reinstall.getByRole("button", { name: "Cancel", exact: true }).click();
  expect(installs).toEqual([{ version: "v1.1.0" }]);
  await actions.click();
  await action.click();
  const [reinstalled] = await Promise.all([
    page.waitForResponse(`**${updatePath}`),
    reinstall
      .getByRole("button", { name: "Force update", exact: true })
      .click(),
  ]);
  expect(reinstalled.status()).toBe(202);
  expect(await reinstalled.json()).toEqual({ version: "v1.1.0" });
  expect(installs).toEqual([
    { version: "v1.1.0" },
    { version: "v1.1.0", force: true },
  ]);
  await actions.click();
  await expect(action).toBeEnabled();
  const spark = await page.request.get(detailPath);
  expect(spark.ok()).toBe(true);
  expect(await spark.json()).toMatchObject({
    connected: true,
    agent_version: "v1.1.0",
    latest_agent_version: "v1.1.0",
    agent_update_available: false,
  });
  expect((await runtimeStatus(page, seedServerIDs.survival)).state).toBe(
    "running",
  );
  expect(enrollments).toBe(0);
});

test("Spark force update is disabled for disconnected or unsupported nodes", async ({
  page,
}) => {
  await login(page);
  // All connected fixture agents support self-update. Remove just this
  // capability from America's detail report to exercise an older peer.
  await page.route("**/api/v1/sparks/mock-america", async (route) => {
    const response = await route.fetch();
    const spark: Spark = await response.json();
    await route.fulfill({
      response,
      json: {
        ...spark,
        capabilities: spark.capabilities?.filter(
          (entry) => entry.id !== Capability.SelfUpdate,
        ),
      },
    });
  });
  await openScreen(page, "sparks", "Sparks");
  for (const name of ["Offline", "America"]) {
    await page
      .getByRole("button", { name: `View details for ${name}`, exact: true })
      .click();
    const details = page.getByRole("dialog");
    await details.getByRole("button", { name: "Actions", exact: true }).click();
    await expect(
      details.getByRole("menuitem", { name: "Force update", exact: true }),
    ).toBeDisabled();
    await page.keyboard.press("Escape");
    await details
      .getByRole("button", { name: "Close", exact: true })
      .first()
      .click();
  }
});

test("schedule history excludes direct server operations", async ({ page }) => {
  await login(page);
  await openScreen(page, "servers", "Servers");
  await page
    .getByRole("button", { name: "Start Creative", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Stop Creative", exact: true }),
  ).toBeEnabled();
  await openScreen(page, "schedules", "Schedules");
  await expect(page.getByRole("table").last().locator("tbody tr")).toHaveCount(
    1,
  );
  const response = await page.request.get("/api/v1/schedules/executions");
  expect(response.ok()).toBeTruthy();
  expect(
    ((await response.json()) as Paginated<ExecutionHistoryItem>).items,
  ).toEqual([
    expect.objectContaining({
      id: "scheduled-run",
      schedule_id: "nightly-restart",
      can_retry_operation: false,
    }),
  ]);
  await page.getByRole("button", { name: "Run now", exact: true }).click();
  await expect(page.getByRole("table").last().locator("tbody tr")).toHaveCount(
    2,
  );
  const history = page.getByRole("table", { name: "Execution history" });
  const manual = history.getByRole("link", { name: "Manual", exact: true });
  await expect(manual).toHaveAttribute("href", "#schedules/nightly-restart");
  await manual.click();
  const details = page
    .getByRole("dialog", { name: "Nightly restart" })
    .getByRole("region", { name: "Execution history" });
  await expect(details.getByText("Manual", { exact: true })).toBeVisible();
});

test("non-admin users cannot open administrator pages", async ({ page }) => {
  await login(page, "viewer");
  for (const [route, label, endpoint] of [
    ["users", "Users", "users"],
    ["statusPages", "Status pages", "status-pages"],
  ] as const) {
    await expect(
      page
        .getByRole("navigation", { name: "Main navigation" })
        .getByRole("link", { name: label, exact: true }),
    ).toHaveCount(0);
    await page.goto(`/#${route}`);
    await expect(
      page.getByText("You do not have access to this page", { exact: true }),
    ).toBeVisible();
    expect((await page.request.get(`/api/v1/${endpoint}`)).status()).toBe(403);
  }
});
