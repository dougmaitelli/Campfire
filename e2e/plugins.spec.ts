import { createHmac, randomBytes } from "node:crypto";
import { crc32 } from "node:zlib";
import type { APIRequestContext, Page } from "@playwright/test";
import type { Plugin, PluginRun } from "../web/src/api/plugins";
import type { Page as Paginated } from "../web/src/api/pagination";
import { Permission } from "../web/src/contracts/permissions";
import { loginWithApi, readAuthenticatedSession } from "./auth";
import {
  expect,
  pageFixture,
  screenshot,
  seedServerIDs,
  test,
} from "./fixtures";
import { createServerRole, grantServerAccess } from "./roles";
import { login, openScreen } from "./screens";

// Store entries uncompressed, without a native ZIP tool or an SDK build.
function archive(files: Record<string, Buffer>) {
  const entries: Buffer[] = [];
  const directory: Buffer[] = [];
  let offset = 0;
  for (const [filename, data] of Object.entries(files)) {
    const name = Buffer.from(filename);
    const header = Buffer.alloc(30);
    header.writeUInt32LE(0x04034b50);
    header.writeUInt16LE(20, 4);
    header.writeUInt32LE(crc32(data), 14);
    header.writeUInt32LE(data.length, 18);
    header.writeUInt32LE(data.length, 22);
    header.writeUInt16LE(name.length, 26);
    const record = Buffer.alloc(46);
    record.writeUInt32LE(0x02014b50);
    record.writeUInt16LE(20, 4);
    header.copy(record, 6, 4);
    record.writeUInt32LE(offset, 42);
    entries.push(header, name, data);
    directory.push(record, name);
    offset += header.length + name.length + data.length;
  }
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50);
  end.writeUInt16LE(directory.length / 2, 8);
  end.writeUInt16LE(directory.length / 2, 10);
  end.writeUInt32LE(
    directory.reduce((total, part) => total + part.length, 0),
    12,
  );
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...entries, ...directory, end]);
}

const updateURL = "https://releases.example.com/gamefeed.campfire-plugin";

function pluginFile(update = false) {
  const manifest = {
    schema: 1,
    id: "community.gamefeed",
    name: "Game feed",
    description: "Process game events for selected servers.",
    author: "Community",
    update_url: update ? undefined : updateURL,
    version: update ? "1.1.0" : "1.0.0",
    api_version: 1,
    permissions: update
      ? ["events.game", "http", "storage"]
      : ["events.game", "http"],
    network: { hosts: [update ? "alerts.example.com" : "events.example.com"] },
    subscriptions: update
      ? []
      : [{ category: "game", rules: [{ type: "player.joined" }] }],
    settings: [
      { key: "channel", label: "Channel", type: "string", required: true },
      { key: "token", label: "Access token", type: "secret", required: true },
      {
        key: "limit",
        label: "Message limit",
        type: "integer",
        required: update || undefined,
      },
      { key: "details", label: "Include details", type: "boolean" },
      ...(update ? [{ key: "prefix", label: "Prefix", type: "string" }] : []),
    ],
  };
  return packageFile(manifest, update);
}

function packageFile(
  manifest: object,
  success: boolean,
  assets?: Record<string, Buffer>,
) {
  // Export memory and handle() i32 without imports or network access.
  const wasm = Buffer.from(
    "0061736d010000000105016000017f03020100050401010101" +
      "071302066d656d6f727902000668616e646c6500000a0601040041" +
      (success ? "000b" : "010b"),
    "hex",
  );
  return packageWasm(manifest, wasm, assets);
}

function packageWasm(
  manifest: object,
  wasm: Buffer,
  assets?: Record<string, Buffer>,
) {
  return {
    name: "gamefeed.campfire-plugin",
    mimeType: "application/zip",
    buffer: archive({
      "manifest.json": Buffer.from(JSON.stringify(manifest)),
      "plugin.wasm": wasm,
      ...assets,
    }),
  };
}

async function openInventory(page: Page) {
  await login(page);
  await openScreen(page, "plugins", "Plugins");
  await expect(page.getByText("No plugins installed")).toBeVisible();
}

async function waitForRuns(page: Page, ...states: string[]) {
  await expect
    .poll(async () => {
      const response = await page.request.get(
        "/api/v1/plugins/community.gamefeed/activity?page=1&page_size=20",
      );
      const data: Paginated<PluginRun> = await response.json();
      return data.items.map((item) => item.state);
    })
    .toEqual(states);
}

async function publish(page: Page, id: string) {
  const event = await page.request.post("/__test/integrations/game-event", {
    headers: { "X-Campfire-E2E": "integration" },
    data: {
      server_id: "survival",
      event: {
        id,
        type: "player.joined",
        title: "Morgan joined the game",
        occurred_at: "2026-10-22T12:00:00Z",
        data: { player: "Morgan" },
      },
    },
  });
  expect(event.ok()).toBeTruthy();
}

test("review a package, configure scoped access, retry a failure, update, roll back and delete", async ({
  page,
}) => {
  await openInventory(page);
  const drawer = page.getByRole("dialog", { name: /^Game feed\b/ });
  const tab = (name: string) => drawer.getByRole("tab", { name, exact: true });
  const action = (name: string) =>
    drawer.getByRole("button", { name, exact: true });
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await page.getByRole("button", { name: "Install plugin" }).click();
  const upload = install.getByLabel("Plugin package");
  await upload.setInputFiles({
    name: "broken.campfire-plugin",
    mimeType: "application/zip",
    buffer: Buffer.from("not a package"),
  });
  await expect(install.getByRole("alert")).toBeVisible();
  await expect(
    install.getByRole("button", { name: "Install plugin" }),
  ).toBeDisabled();
  await upload.setInputFiles(pluginFile());
  await expect(install.getByText(updateURL)).toBeVisible();
  await expect(
    install.getByRole("list", { name: "Allowed HTTPS hosts" }),
  ).toContainText("events.example.com");
  await expect(
    install.getByRole("list", { name: "Events it listens to" }),
  ).toContainText("player.joined");
  await expect(
    install.getByRole("list", { name: "Permissions" }).getByRole("listitem"),
  ).toHaveText([/events\.game/, /http/]);
  await install.getByRole("button", { name: "Install plugin" }).click();
  await expect(drawer.getByText("Installed", { exact: true })).toBeVisible();
  await expect(drawer.getByText(updateURL)).toBeVisible();
  await tab("Permissions").click();
  await expect(action("Enable plugin")).toBeDisabled();
  await tab("Settings").click();
  await drawer.getByLabel("Channel", { exact: true }).fill("community");
  await drawer
    .getByLabel("Access token", { exact: true })
    .fill("plugin-browser-test-secret");
  await drawer.getByLabel("Message limit").fill("12");
  await drawer.getByRole("switch", { name: "Include details" }).check();
  await drawer.getByRole("checkbox", { name: /^Survival/ }).check();
  await action("Save changes").click();
  await expect(drawer.getByText("Survival (survival)")).toBeVisible();
  await tab("Settings").click();
  await expect(drawer.getByLabel("Access token", { exact: true })).toHaveValue(
    "",
  );
  await expect(drawer.getByLabel("Message limit")).toHaveValue("12");
  await expect(
    drawer.getByRole("switch", { name: "Include details" }),
  ).toBeChecked();
  await screenshot(page, "plugins-settings.png", drawer);
  // Subsequent saves replace all settings, including untouched int64 values.
  const maxInt64 = "9223372036854775807";
  await drawer.getByLabel("Message limit").fill(maxInt64);
  await drawer.getByLabel("Channel", { exact: true }).fill("game-room");
  await action("Save changes").click();
  const approval = page.getByRole("dialog", {
    name: "Enable plugin?",
    exact: true,
  });
  await action("Enable plugin").click();
  await expect(approval).toContainText("Survival (survival)");
  await expect(approval).not.toContainText("Creative");
  await expect(approval).toContainText("events.example.com");
  await approval.getByRole("button", { name: "Approve and enable" }).click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  await action("Actions").click();
  await expect(drawer.getByRole("menuitem")).toHaveText(["Check for updates"]);
  await action("Actions").click();
  await expect(action("Delete")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(drawer).toHaveCount(0);
  await page.getByRole("button", { name: "Check updates" }).click();
  await expect(
    page.getByRole("columnheader", { name: "Updates" }),
  ).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "Update available", exact: true }),
  ).toBeVisible();
  await screenshot(page, "plugins.png");
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "plugins-mobile.png");
  await page.setViewportSize({ width: 1400, height: 900 });

  await publish(page, "plugin-browser");
  await waitForRuns(page, "failed");
  await page.getByRole("button", { name: "Game feed" }).click();
  await tab("Activity").click();
  await expect(
    drawer.getByRole("row").filter({ hasText: "player.joined" }),
  ).toContainText("Failed");
  await action("Retry").click();
  await expect
    .poll(async () => {
      const result = await page.request.get(
        "/api/v1/plugins/community.gamefeed",
      );
      const plugin: Plugin = await result.json();
      return plugin.failures;
    })
    .toBe(2);
  await tab("Settings").click();
  await drawer.getByRole("checkbox", { name: /^Survival/ }).uncheck();
  await drawer.getByLabel("Channel", { exact: true }).fill("live-room");
  await drawer
    .getByLabel("Access token", { exact: true })
    .fill("rotated-token");
  await action("Save changes").click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  await publish(page, "plugin-unassigned");
  await tab("Settings").click();
  await expect(drawer.getByLabel("Channel", { exact: true })).toHaveValue(
    "live-room",
  );
  await expect(drawer.getByLabel("Access token", { exact: true })).toHaveValue(
    "",
  );
  await expect(
    drawer.getByRole("checkbox", { name: /^Survival/ }),
  ).not.toBeChecked();
  await drawer.getByRole("checkbox", { name: /^Survival/ }).check();
  await action("Save changes").click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  await publish(page, "plugin-reassigned");
  await waitForRuns(page, "failed", "failed");

  async function disable() {
    await action("Disable plugin").click();
    await page
      .getByRole("dialog", { name: "Disable plugin?", exact: true })
      .getByRole("button", { name: "Disable plugin" })
      .click();
    await expect(drawer.getByText("Disabled", { exact: true })).toBeVisible();
  }
  await disable();
  await action("Actions").click();
  await drawer.getByRole("menuitem", { name: "Update from file" }).click();
  const update = page.getByRole("dialog", { name: "Update plugin" });
  await update.getByLabel("Plugin package").setInputFiles(pluginFile(true));
  await expect(update.getByText("Previous update URL")).toBeVisible();
  await expect(update.getByText(updateURL)).toBeVisible();
  await expect(update.getByRole("list", { name: "Permissions" })).toContainText(
    /storage.*Added/,
  );
  const hosts = update.getByRole("list", { name: "Allowed HTTPS hosts" });
  await expect(hosts.getByRole("listitem")).toHaveText([
    /alerts\.example\.com.*Added/,
    /events\.example\.com.*Removed/,
  ]);
  await expect(
    update.getByRole("list", { name: "Events it listens to" }),
  ).toHaveText("Game events");
  const changes = update.getByRole("region", { name: "Settings changes" });
  await expect(changes).toContainText(/limit.*Changed.*Required.*Optional/);
  await expect(changes).toContainText(/prefix.*Added.*Optional/);
  await expect(changes).not.toContainText("rotated-token");
  await screenshot(page, "plugins-update.png", update);
  await update.getByRole("button", { name: "Update plugin" }).click();
  await expect(drawer.getByText("1.1.0", { exact: true })).toBeVisible();
  await expect(drawer.getByText("Update URL", { exact: true })).toHaveCount(0);
  await tab("Settings").click();
  await expect(drawer.getByLabel("Message limit")).toHaveValue(maxInt64);
  await expect(drawer.getByLabel("Channel", { exact: true })).toHaveValue(
    "live-room",
  );
  await expect(drawer.getByLabel("Access token", { exact: true })).toHaveValue(
    "",
  );
  await tab("Permissions").click();
  await action("Enable plugin").click();
  await expect(approval).toContainText("alerts.example.com");
  await expect(approval).not.toContainText("events.example.com");
  await approval.getByRole("button", { name: "Approve and enable" }).click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  await publish(page, "plugin-browser-update");
  await waitForRuns(page, "delivered", "failed", "failed");
  await tab("Activity").click();
  await expect(drawer.getByText("Succeeded", { exact: true })).toBeVisible();
  await expect(
    drawer.getByText("Retry unavailable for this package or server scope."),
  ).toHaveCount(2);
  await expect(action("Retry")).toHaveCount(0);

  await page.goto("/#plugins?activity_community.gamefeed_page_size=1");
  const currentPage = drawer.getByRole("textbox", { name: "Go to page" });
  const size = drawer.getByRole("combobox", { name: "Show rows per page" });
  await expect(size).toHaveText("1");
  await action("Next").click();
  await expect(currentPage).toHaveValue("2");
  await expect(drawer.getByText("Failed", { exact: true })).toBeVisible();
  await size.click();
  await page.getByRole("option", { name: "50", exact: true }).click();
  await expect(currentPage).toHaveCount(0);
  await expect(drawer.getByRole("row")).toHaveCount(4);
  await page.goBack();
  await expect(currentPage).toHaveValue("2");
  await expect(size).toHaveText("1");
  await page.goBack();
  await expect(drawer.getByText("Succeeded", { exact: true })).toBeVisible();
  await expect(currentPage).toHaveValue("1");
  await page.goForward();
  await expect(currentPage).toHaveValue("2");
  await expect(drawer.getByText("Failed", { exact: true })).toBeVisible();
  await page.goForward();
  await expect(size).toHaveText("50");
  await expect(drawer.getByRole("row")).toHaveCount(4);

  const activityURL = page.url();
  await tab("Settings").click();
  const channel = drawer.getByLabel("Channel", { exact: true });
  const token = drawer.getByLabel("Access token", { exact: true });
  const discard = page.getByRole("dialog", { name: "Discard changes" });
  await channel.fill("unsaved");
  await token.fill("unsaved-secret");
  // Valid numeric input, but outside the server's signed 64-bit range.
  await drawer.getByLabel("Message limit").fill("9223372036854775808");
  await action("Save changes").click();
  const saveError = drawer.getByRole("alert");
  await expect(saveError).toContainText("Invalid plugin");
  await page.goBack();
  await discard.getByRole("button", { name: "Cancel" }).click();
  await expect(page).toHaveURL(activityURL);
  await expect(channel).toHaveValue("unsaved");
  await expect(token).toHaveValue("unsaved-secret");
  await expect(saveError).toBeVisible();
  await page.goBack();
  await discard.getByRole("button", { name: "Discard changes" }).click();
  await expect(channel).toHaveValue("live-room");
  await expect(token).toHaveValue("");
  await expect(saveError).toHaveCount(0);
  await page.goForward();
  await expect(page).toHaveURL(activityURL);
  await tab("Activity").click();
  await expect(size).toHaveText("50");
  await expect(discard).toHaveCount(0);

  await tab("Overview").click();
  await disable();
  await action("Actions").click();
  await drawer.getByRole("menuitem", { name: "Roll back" }).click();
  const rollback = page.getByRole("dialog", { name: "Roll back" });
  await expect(
    rollback.getByRole("region", { name: "Settings changes" }),
  ).toContainText(/prefix.*Removed/);
  await expect(rollback.getByText(updateURL)).toBeVisible();
  await expect(
    rollback.getByRole("list", { name: "Permissions" }),
  ).toContainText(/storage.*Removed/);
  await expect(
    rollback.getByRole("list", { name: "Allowed HTTPS hosts" }),
  ).toHaveText(/events\.example\.com.*Added.*alerts\.example\.com.*Removed/);
  await expect(
    rollback.getByText("player.joined", { exact: true }),
  ).toBeVisible();
  await expect(rollback.getByText(updateURL)).toBeVisible();
  await rollback.getByRole("button", { name: "Roll back" }).click();
  await expect(drawer.getByText("Disabled", { exact: true })).toBeVisible();
  await expect(drawer.getByText(updateURL)).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(
    page
      .getByRole("table", { name: "Plugins" })
      .getByRole("row")
      .filter({ hasText: "Game feed" }),
  ).toContainText("1.0.0");
  await page.getByRole("button", { name: "Game feed" }).click();
  await tab("Settings").click();
  await drawer.getByRole("checkbox", { name: /Remove saved secret/ }).check();
  await action("Save changes").click();
  await expect(action("Enable plugin")).toBeDisabled();
  await tab("Settings").click();
  const survival = drawer.getByRole("checkbox", { name: /^Survival/ });
  await expect(survival).toBeChecked();
  await survival.uncheck();
  await action("Save changes").click();
  await expect(action("Enable plugin")).toBeDisabled();
  await tab("Settings").click();
  await expect(survival).not.toBeChecked();
  await tab("Overview").click();
  await action("Delete").click();
  const deletion = page.getByRole("dialog", {
    name: "Delete plugin?",
    exact: true,
  });
  await expect(deletion).toContainText(
    /permanently delete .*associated schedule definitions/i,
  );
  await expect(deletion).toContainText(
    /execution history and audit records will be retained/i,
  );
  await deletion.getByRole("button", { name: "Cancel" }).click();
  await action("Delete").click();
  await deletion.getByRole("button", { name: "Delete" }).click();
  await expect(page.getByText("No plugins installed")).toBeVisible();
});

test("a failed session check after saving an enabled sign-in provider hides management until Retry", async ({
  page,
}) => {
  await openInventory(page);
  const file = packageFile(
    {
      schema: 1,
      id: "example.login",
      name: "Team ID",
      version: "1.0.0",
      api_version: 1,
      permissions: ["auth.provider"],
      auth_provider: { issuer: "https://login.example.org/tenant" },
    },
    true,
  );
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(file);
  await install.getByRole("button", { name: "Install plugin" }).click();
  const drawer = page.getByRole("dialog", { name: "Team ID" });
  const settings = drawer.getByRole("tab", { name: "Settings" });
  const client = drawer.getByLabel("Client ID", { exact: true });
  const save = drawer.getByRole("button", { name: "Save changes" });
  await settings.click();
  await client.fill("campfire");
  await save.click();
  await drawer.getByRole("button", { name: "Enable plugin" }).click();

  const callback =
    "https://panel.example.test/api/v1/auth/plugins/example.login/callback";
  await page.route("**/api/v1/plugins/example.login/enable", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), auth_callback_url: callback },
    });
  });
  await page.getByRole("button", { name: "Approve and enable" }).click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  await settings.click();
  await expect(drawer.getByText(callback, { exact: true })).toBeVisible();
  await client.fill("campfire-replacement");
  await page.route("**/api/v1/auth/session", (route) => route.abort(), {
    times: 1,
  });
  const saved = page.waitForResponse(
    "**/api/v1/plugins/example.login/configuration",
  );
  await save.click();
  const plugin: Plugin = await (await saved).json();
  expect(plugin.settings._auth_client_id).toBe("campfire-replacement");

  const retry = page.getByRole("button", { name: "Retry", exact: true });
  await expect(retry).toBeVisible();
  await expect(drawer).toHaveCount(0);
  const navigation = page.getByRole("navigation", { name: "Main navigation" });
  await expect(navigation).toHaveCount(0);
  await page.context().clearCookies();
  await retry.click();
  await expect(page.getByLabel("Password", { exact: true })).toBeVisible();
  await expect(navigation).toHaveCount(0);
});

test("review a publisher update before disabling, replacing and reapproving", async ({
  page,
}) => {
  await openInventory(page);
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(pluginFile());
  await install.getByRole("button", { name: "Install plugin" }).click();

  const drawer = page.getByRole("dialog", { name: /^Game feed\b/ });
  const actions = drawer.getByRole("button", { name: "Actions", exact: true });
  const daily = drawer.getByLabel("Check daily for updates");
  const settings = drawer.getByRole("tab", { name: "Settings" });
  const overview = drawer.getByRole("tab", { name: "Overview" });
  await expect(drawer.getByText(updateURL)).toBeVisible();
  await expect(daily).toHaveCount(0);
  await settings.click();
  await expect(drawer.getByText(updateURL)).toBeVisible();
  await expect(daily).not.toBeChecked();
  await daily.check();
  await overview.click();
  await page.getByRole("button", { name: "Discard changes" }).click();
  await settings.click();
  await expect(daily).not.toBeChecked();
  await daily.check();
  await drawer.getByLabel("Channel", { exact: true }).fill("community");
  await drawer.getByLabel("Access token", { exact: true }).fill("test-token");
  await drawer.getByRole("checkbox", { name: /^Survival/ }).check();
  await drawer.getByRole("button", { name: "Save changes" }).click();
  await drawer.getByRole("button", { name: "Enable plugin" }).click();
  await page.getByRole("button", { name: "Approve and enable" }).click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  await settings.click();
  await expect(daily).toBeChecked();
  await overview.click();
  await actions.click();
  await drawer.getByRole("menuitem", { name: "Check for updates" }).click();
  await expect(drawer.getByText("1.1.0 available")).toBeVisible();
  await expect(drawer.getByText("Last checked")).toBeVisible();
  await page.keyboard.press("Escape");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Game feed" }).click();
  for (const name of ["Overview", "Activity", "Permissions", "Settings"]) {
    await drawer.getByRole("tab", { name, exact: true }).click();
    await expect(
      drawer.getByRole("heading", { name: /Game feed.*Update available/ }),
    ).toBeVisible();
  }
  await actions.click();
  await expect(drawer.getByRole("menuitem")).toHaveText([
    "Review update",
    "Check for updates",
  ]);
  await screenshot(page, "plugins-update-menu-mobile.png", drawer);
  await drawer.getByRole("menuitem", { name: "Review update" }).click();

  const review = page.getByRole("dialog", { name: "Update plugin" });
  await expect(review.getByRole("list", { name: "Permissions" })).toContainText(
    /storage.*Added/,
  );
  const installed = async () => {
    const result = await page.request.get("/api/v1/plugins/community.gamefeed");
    return (await result.json()) as Plugin;
  };
  expect((await installed()).state).toBe("enabled");
  await review.getByRole("button", { name: "Disable plugin" }).click();
  await page
    .getByRole("dialog", { name: "Disable plugin?", exact: true })
    .getByRole("button", { name: "Disable plugin" })
    .click();
  await review.getByRole("button", { name: "Update plugin" }).click();
  await expect(drawer.getByText("1.1.0", { exact: true })).toBeVisible();
  await expect(drawer.getByText("Disabled", { exact: true })).toBeVisible();
  await settings.click();
  await expect(daily).toBeChecked();
  await overview.click();
  const updated = await installed();
  expect(updated.settings.channel).toBe("community");
  expect(updated.configured_secrets).toContain("token");
  expect(updated.previous_manifest?.version).toBe("1.0.0");
  await actions.click();
  await expect(drawer.getByRole("menuitem")).toHaveText([
    "Check for updates",
    "Update from file",
    "Roll back",
  ]);
  await drawer.getByRole("menuitem", { name: "Check for updates" }).click();
  await expect(drawer.getByText("Up to date")).toBeVisible();
  await expect(drawer.getByText("Update available")).toHaveCount(0);
  await drawer.getByRole("tab", { name: "Permissions" }).click();
  await drawer.getByRole("button", { name: "Enable plugin" }).click();
  const approval = page.getByRole("dialog", { name: "Enable plugin?" });
  await expect(approval).toContainText("storage");
  await approval.getByRole("button", { name: "Approve and enable" }).click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();

  const running = await installed();
  await settings.click();
  await daily.uncheck();
  await actions.click();
  await drawer.getByRole("menuitem", { name: "Check for updates" }).click();
  await expect(drawer.getByText("Up to date")).toBeVisible();
  await expect(daily).not.toBeChecked();
  await drawer.getByRole("button", { name: "Save changes" }).click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  expect((await installed()).revision).toBe(running.revision);
  await settings.click();
  await expect(daily).not.toBeChecked();
});

test("a partial failure offers no retry or manual status change", async ({
  page,
}) => {
  await openInventory(page);
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(pluginFile());
  await install.getByRole("button", { name: "Install plugin" }).click();

  const error = "A request failed. Retrying could repeat a completed request.";
  await page.route("**/plugins/community.gamefeed/activity?*", (route) =>
    route.fulfill({
      json: pageFixture<PluginRun>([
        {
          id: 1,
          revision: "partial",
          server_id: "survival",
          event_id: "join-1",
          type: "player.joined",
          state: "failed",
          error,
          attempts: 1,
          can_retry: false,
          created_at: 1,
          updated_at: 1,
        },
      ]),
    }),
  );
  const drawer = page.getByRole("dialog", { name: "Game feed", exact: true });
  await drawer.getByRole("tab", { name: "Activity" }).click();
  const row = drawer.getByRole("row").filter({ hasText: "join-1" });
  await expect(row.getByText("Failed", { exact: true })).toBeVisible();
  await expect(row.getByText(error)).toBeVisible();
  await expect(row.getByRole("button")).toHaveCount(0);
});

async function reviewActionPlugin(page: Page, name: string) {
  const drawer = page.getByRole("dialog", { name, exact: true });
  await drawer.getByRole("tab", { name: "Settings" }).click();
  await drawer.getByRole("checkbox", { name: /^Survival/ }).check();
  await drawer.getByRole("button", { name: "Save changes" }).click();
  await drawer.getByRole("button", { name: "Enable plugin" }).click();
  return page.getByRole("dialog", { name: "Enable plugin?" });
}

test("server information grants include all game fields without subscribing to events", async ({
  page,
}) => {
  await openInventory(page);
  const file = packageFile(
    {
      schema: 1,
      id: "community.gamefeed",
      name: "Server report",
      version: "1.0.0",
      api_version: 1,
      permissions: [
        "servers.game_state",
        "servers.metrics",
        "servers.settings",
      ],
      actions: [{ id: "report", name: "Run report", triggers: ["manual"] }],
    },
    true,
  );
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(file);
  await install.getByRole("button", { name: "Install plugin" }).click();
  const report = page.getByRole("dialog", { name: "Server report" });
  await report.getByRole("tab", { name: "Settings" }).click();
  await expect(report).toContainText("every manual action");
  const approval = await reviewActionPlugin(page, "Server report");
  await expect(approval).toContainText(
    "server owners and users with Run plugin actions",
  );
  await expect(approval).toContainText("saved credentials");
  const grants = approval.getByRole("list", { name: "Permissions" });
  await expect(grants.getByRole("listitem")).toHaveText([
    /servers\.game_state.*player counts.*all custom game fields.*player names/,
    /servers\.metrics.*CPU, memory and disk usage/,
    /servers\.settings.*resource limits.*restart policy/,
  ]);
  await expect(
    approval.getByRole("list", { name: "Events it listens to" }),
  ).toHaveCount(0);
  await approval.getByRole("button", { name: "Approve and enable" }).click();
  const drawer = page.getByRole("dialog", { name: "Server report" });
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  await publish(page, "unexpected");
  await waitForRuns(page);
});

test("an approved plugin action sends a plain-text notification to the server inbox", async ({
  page,
}) => {
  await openInventory(page);
  const title = "Daily report";
  const body = "Players online: <b>3</b> & José";
  const titleSize = Buffer.byteLength(title);
  const bodySize = Buffer.byteLength(body);
  // handle() returns campfire.notify(0, titleSize, titleSize, bodySize).
  // Both strings fit in one data segment with single-byte lengths and offsets.
  const wasm = Buffer.concat([
    Buffer.from(
      "0061736d01000000010d0260047f7f7f7f017f6000017f" +
        "0213010863616d7066697265066e6f746966790000" +
        "03020101050401010101071302066d656d6f727902000668616e646c650001" +
        "0a0e010c00410041",
      "hex",
    ),
    Buffer.from([titleSize, 0x41, titleSize, 0x41, bodySize, 0x10, 0, 0x0b]),
    Buffer.from([
      0x0b,
      6 + titleSize + bodySize,
      1,
      0,
      0x41,
      0,
      0x0b,
      titleSize + bodySize,
    ]),
    Buffer.from(title + body),
  ]);
  const file = packageWasm(
    {
      schema: 1,
      id: "community.gamefeed",
      name: "Game feed",
      version: "1.0.0",
      api_version: 1,
      permissions: ["notifications.send"],
      actions: [{ id: "report", name: "Send report", triggers: ["manual"] }],
    },
    wasm,
  );
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(file);
  await install.getByRole("button", { name: "Install plugin" }).click();
  const approval = await reviewActionPlugin(page, "Game feed");
  await expect(approval.getByRole("list", { name: "Permissions" })).toHaveText(
    /notifications\.send.*inbox.*share data with everyone who can view the server/,
  );
  await approval.getByRole("button", { name: "Approve and enable" }).click();
  const drawer = page.getByRole("dialog", { name: "Game feed", exact: true });
  await drawer.getByRole("combobox", { name: "Server" }).click();
  await page.getByRole("option", { name: /Survival/ }).click();
  await drawer.getByRole("combobox", { name: "Plugin action" }).click();
  await page.getByRole("option", { name: /Send report/ }).click();
  const run = drawer.getByRole("button", { name: "Run now" });
  await run.click();
  await waitForRuns(page, "delivered");
  await run.click();
  await waitForRuns(page, "delivered", "delivered");
  await drawer.getByRole("tab", { name: "Activity" }).click();
  await expect(drawer.getByText("Inbox notification created")).toBeVisible();
  await expect(
    drawer.getByText("Duplicate notification suppressed"),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await openScreen(page, "notifications", "Notifications");
  const notice = page.getByRole("article", { name: /community\.gamefeed/ });
  const heading = notice.getByRole("heading");
  await expect(heading).toContainText("community.gamefeed");
  await expect(heading).toContainText("Survival");
  await expect(heading).toContainText(title);
  await expect(notice.getByText(body, { exact: true })).toBeVisible();
  await expect(notice).toContainText("Info · Plugin");
});

test("a signed webhook requests one tracked restart without exposing its signing key", async ({
  page,
}) => {
  await openInventory(page);
  const file = packageWasm(
    {
      schema: 1,
      id: "community.gamefeed",
      name: "Game feed",
      version: "1.0.0",
      api_version: 1,
      permissions: ["servers.power"],
      actions: [{ id: "deploy", name: "Deploy", triggers: ["webhook"] }],
    },
    // handle() returns campfire.server_restart() without reading guest data.
    Buffer.concat([
      Buffer.from("0061736d010000000105016000017f021b0108", "hex"),
      Buffer.from("campfire\x0eserver_restart"),
      Buffer.from(
        "000003020100050401010101071302066d656d6f727902000668616e646c650001" +
          "0a0601040010000b",
        "hex",
      ),
    ]),
  );
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(file);
  await install.getByRole("button", { name: "Install plugin" }).click();
  const drawer = page.getByRole("dialog", { name: "Game feed", exact: true });
  const key = randomBytes(32).toString("hex");
  await drawer.getByRole("tab", { name: "Settings" }).click();
  await drawer.getByLabel("Webhook signing key", { exact: true }).fill(key);
  await drawer.getByRole("checkbox", { name: /^Survival/ }).check();
  await drawer.getByRole("button", { name: "Save changes" }).click();
  await drawer.getByRole("button", { name: "Enable plugin" }).click();
  const approval = page.getByRole("dialog", { name: "Enable plugin?" });
  await expect(approval.getByRole("list", { name: "Permissions" })).toHaveText(
    /servers\.power.*Start, stop, restart or force stop.*unsaved data/,
  );
  await expect(approval).toContainText("Webhook");
  await expect(approval).not.toContainText("every manual action");
  await expect(approval).toContainText("caller’s power permission");
  await approval.getByRole("button", { name: "Approve and enable" }).click();
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  const path =
    "/api/v1/public/plugins/community.gamefeed/webhooks/deploy/survival";
  const endpoints = drawer.getByRole("region", { name: "Webhook endpoints" });
  await expect(endpoints).toContainText(path);
  await expect(drawer.getByRole("button", { name: "Run now" })).toHaveCount(0);
  await drawer.getByRole("tab", { name: "Settings" }).click();
  await expect(drawer.getByLabel("Webhook signing key")).toHaveValue("");

  const body = '{"version":"1.0"}';
  const send = (id: string) => {
    const timestamp = String(Math.floor(Date.now() / 1000));
    const signature = createHmac("sha256", key)
      .update(`${timestamp}\n${id}\n${path}\n${body}`)
      .digest("hex");
    return page.request.post(path, {
      data: body,
      headers: {
        "Content-Type": "application/json",
        "X-Campfire-Timestamp": timestamp,
        "X-Campfire-Delivery": id,
        "X-Campfire-Signature": signature,
      },
    });
  };
  expect((await send("first")).status()).toBe(202);
  expect((await send("first")).status()).toBe(202);
  expect((await send("second")).status()).toBe(202);
  await waitForRuns(page, "delivered", "delivered");
  await drawer.getByRole("tab", { name: "Activity" }).click();
  const blocked = drawer.getByRole("row", { name: /Request blocked/ });
  await expect(blocked).toBeVisible();
  await expect(blocked.getByRole("link")).toHaveCount(0);
  await drawer.getByRole("link", { name: /Request accepted/ }).click();
  await expect(
    page.getByRole("dialog", { name: "Server restart", exact: true }),
  ).toContainText("Requested by plugin community.gamefeed");
});

test("named actions run only by their declared triggers on an approved server", async ({
  page,
}) => {
  await openInventory(page);
  const file = packageFile(
    {
      schema: 1,
      id: "community.gamefeed",
      name: "Game feed",
      version: "1.0.0",
      api_version: 1,
      actions: [
        {
          id: "report",
          name: "Daily report",
          triggers: ["schedule"],
          description: "Summarize the day.",
          suggested_cron: "0 8 * * *",
        },
        { id: "preview", name: "Preview report", triggers: ["manual"] },
        {
          id: "digest",
          name: "Send digest",
          triggers: ["schedule", "manual"],
          suggested_cron: "0 7 * * *",
        },
      ],
    },
    true,
  );
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(file);
  await expect(install).toContainText("Summarize the day.");
  await expect(install).toContainText("Suggested cron: 0 8 * * *");
  await install.getByRole("button", { name: "Install plugin" }).click();
  const drawer = page.getByRole("dialog", { name: "Game feed", exact: true });
  await expect(drawer).toContainText("Daily report");
  await expect(drawer.getByRole("button", { name: "Run now" })).toHaveCount(0);
  const serverPage = await page.context().newPage();
  const initial = serverPage.waitForResponse((res) =>
    res.url().endsWith("/servers/survival/plugins/actions"),
  );
  await serverPage.goto("/#servers/survival/console");
  expect(await (await initial).json()).toEqual([]);
  const approval = await reviewActionPlugin(page, "Game feed");
  await expect(approval).toContainText("Scheduled · Manual");
  await expect(approval).toContainText("Preview report");
  await approval.getByRole("button", { name: "Approve and enable" }).click();

  const manual = drawer.getByRole("button", { name: "Run now" });
  await expect(manual).toBeDisabled();
  await serverPage.getByRole("button", { name: "More server actions" }).click();
  await expect(
    serverPage.getByRole("menuitem", { name: "Run plugin action" }),
  ).toBeVisible();
  await serverPage.close();
  await drawer.getByRole("combobox", { name: "Server" }).click();
  await expect(page.getByRole("option", { name: /Creative/ })).toHaveCount(0);
  await page.getByRole("option", { name: /Survival/ }).click();
  await drawer.getByRole("combobox", { name: "Plugin action" }).click();
  await expect(page.getByRole("option", { name: /Daily report/ })).toHaveCount(
    0,
  );
  await page.getByRole("option", { name: /Preview report/ }).click();
  await screenshot(
    page,
    "plugin-actions.png",
    drawer.getByRole("region", { name: "Run an action" }),
  );
  await manual.click();
  await expect(drawer).toContainText("Action queued. Check Activity");
  await waitForRuns(page, "delivered");
  await drawer.getByRole("tab", { name: "Activity" }).click();
  await expect(
    drawer.getByRole("row").filter({ hasText: "manual.preview" }),
  ).toContainText("survival");
  await page.keyboard.press("Escape");
  await openScreen(page, "schedules", "Schedules");
  const schedules = page.getByRole("table", {
    name: "Schedules",
    exact: true,
  });
  await expect(schedules).not.toContainText("community.gamefeed");
  await page.getByRole("button", { name: "+ Create schedule" }).click();
  const editor = page.getByRole("dialog", { name: "Create schedule" });
  const field = (name: string) =>
    editor.getByRole("combobox", { name, exact: true });
  const save = editor.getByRole("button", { name: "Save schedule" });
  const running = editor.getByLabel("Only run when the server is running");
  await running.check();
  await field("Action").click();
  await page.getByRole("option", { name: "Run plugin" }).click();
  await expect(running).toHaveCount(0);
  async function selectReport() {
    await field("Server").click();
    await page.getByRole("option", { name: "Survival" }).click();
    await expect(field("Plugin")).toHaveText("Choose a plugin");
    await field("Plugin").click();
    await page.getByRole("option", { name: /Game feed/ }).click();
    await field("Plugin action").click();
    await expect(
      page.getByRole("option", { name: /Preview report/ }),
    ).toHaveCount(0);
    await page.getByRole("option", { name: /Daily report/ }).click();
    await expect(editor).toContainText("Summarize the day.");
  }
  await selectReport();
  await field("Server").click();
  await page.getByRole("option", { name: /Creative/ }).click();
  await expect(editor).toContainText("No scheduled plugin actions");
  await expect(save).toBeDisabled();
  await selectReport();
  const cron = editor.getByLabel("Cron schedule", { exact: true });
  await expect(cron).toHaveValue("0 3 * * *");
  await editor.getByRole("button", { name: /Use suggested cron/ }).click();
  await expect(cron).toHaveValue("0 8 * * *");
  const name = editor.getByLabel("Name", { exact: true });
  await expect(name).toHaveValue("Survival - Daily report at 8am");
  await expect(editor.getByText(/08:00 AM UTC/)).toHaveCount(3);
  await screenshot(page, "schedule-plugin.png", editor);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "schedule-plugin-mobile.png", editor);
  await page.setViewportSize({ width: 1400, height: 900 });
  await name.fill("Morning bulletin");
  await save.click();
  const row = schedules
    .getByRole("row")
    .filter({ hasText: "Morning bulletin" });
  await expect(row).toContainText("community.gamefeed / report");
  await expect(row.getByRole("button", { name: "Run now" })).toHaveCount(0);
  const details = page.getByRole("dialog", { name: "Morning bulletin" });
  await row.getByRole("button", { name: /View details/ }).click();
  await expect(details).toContainText("Package digest");
  await details.getByRole("button", { name: "Edit schedule" }).click();
  const edit = page.getByRole("dialog", { name: "Edit schedule" });
  await expect(
    edit.getByRole("combobox", { name: "Action", exact: true }),
  ).toBeDisabled();
  await edit.getByRole("combobox", { name: "Plugin action" }).click();
  await page.getByRole("option", { name: /Send digest/ }).click();
  await expect(edit.getByLabel("Cron schedule", { exact: true })).toHaveValue(
    "0 8 * * *",
  );
  await edit.getByRole("button", { name: "Save schedule" }).click();
  await expect(row).toContainText("community.gamefeed / digest");
  const enabled = row.getByRole("switch");
  await expect(enabled).toBeChecked();
  await enabled.click();
  await expect(enabled).not.toBeChecked();
  await row.getByRole("button", { name: "Run now" }).click();
  await waitForRuns(page, "delivered", "delivered");
  await row.getByRole("button", { name: /View details/ }).click();
  const history = details.getByRole("region", { name: "Execution history" });
  await expect(history).toContainText("community.gamefeed / digest");
  await expect(history).toContainText("Succeeded");
  const invocation = await history.getByText(/^action:\S+$/).innerText();
  await page.keyboard.press("Escape");
  await expect(details).toHaveCount(0);
  await expect(
    page.getByRole("table", { name: "Execution history" }),
  ).toContainText(invocation);
  await page.goto("/#plugins");
  await page.getByRole("button", { name: "Game feed" }).click();
  await drawer.getByRole("tab", { name: "Activity" }).click();
  await expect(
    drawer.getByRole("row").filter({ hasText: "manual.digest" }),
  ).toContainText(invocation);

  await drawer.getByRole("tab", { name: "Overview" }).click();
  await drawer.getByRole("button", { name: "Disable plugin" }).click();
  await page
    .getByRole("dialog", { name: "Disable plugin?", exact: true })
    .getByRole("button", { name: "Disable plugin" })
    .click();
  await expect(drawer.getByText("Disabled", { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await openScreen(page, "schedules", "Schedules");
  await expect(row).toBeVisible();
  await expect(row.getByRole("button", { name: "Run now" })).toHaveCount(0);
  await row.getByRole("button", { name: /View details/ }).click();
  await expect(details.getByText("Unavailable", { exact: true })).toBeVisible();
});

test("deleting a newly selected server preserves other assignments and unsaved settings", async ({
  page,
}) => {
  await openInventory(page);
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(pluginFile());
  await install.getByRole("button", { name: "Install plugin" }).click();

  const drawer = page.getByRole("dialog", { name: "Game feed", exact: true });
  await drawer.getByRole("tab", { name: "Settings" }).click();
  const channel = drawer.getByLabel("Channel", { exact: true });
  const token = drawer.getByLabel("Access token", { exact: true });
  const save = drawer.getByRole("button", { name: "Save changes" });
  await channel.fill("draft-channel");
  await token.fill("draft-token");
  const survival = drawer.getByRole("checkbox", { name: /^Survival/ });
  const creative = drawer.getByRole("checkbox", { name: /^Creative/ });
  await survival.check();
  await creative.check();

  const { csrf_token } = await readAuthenticatedSession(
    await page.request.get("/api/v1/auth/session"),
  );
  const deleted = await page.request.delete("/api/v1/servers/survival", {
    headers: { "X-CSRF-Token": csrf_token },
  });
  expect(deleted.ok()).toBeTruthy();
  await save.click();
  await expect(
    drawer.getByText(/Server survival is unavailable/),
  ).toBeVisible();
  await expect(survival).toHaveCount(0);
  await expect(creative).toBeChecked();
  await expect(channel).toHaveValue("draft-channel");
  await expect(token).toHaveValue("draft-token");
  await save.click();
  await expect(drawer.getByText(/Creative.*\(creative\)/)).toBeVisible();
});

test("an external package update preserves a draft until reload, and Back discards edits once", async ({
  page,
}) => {
  await page.clock.install();
  await openInventory(page);
  const { csrf_token } = await readAuthenticatedSession(
    await page.request.get("/api/v1/auth/session"),
  );
  const headers = {
    "X-CSRF-Token": csrf_token,
    Origin: new URL(page.url()).origin,
    "Content-Type": "application/zip",
  };
  const base = "/api/v1/plugins";
  const install = await page.request.post(base, {
    headers,
    data: pluginFile().buffer,
  });
  expect(install.status()).toBe(201);
  const plugin: Plugin = await install.json();
  await page.clock.fastForward(11000);
  await page.getByRole("button", { name: "Game feed" }).click();
  const drawer = page.getByRole("dialog", { name: "Game feed", exact: true });
  await drawer.getByRole("tab", { name: "Settings" }).click();
  const channel = drawer.getByLabel("Channel", { exact: true });
  const token = drawer.getByLabel("Access token", { exact: true });
  await token.fill("draft-replacement");
  await channel.fill("one\ntwo");
  await page.keyboard.press("ControlOrMeta+a");

  const update = await page.request.put(
    `${base}/${plugin.manifest.id}/package`,
    {
      headers: { ...headers, "If-Match": `"${plugin.revision}"` },
      data: pluginFile(true).buffer,
    },
  );
  expect(update.status()).toBe(200);
  await page.clock.fastForward(11000);
  await expect(drawer.getByText(/This plugin has changed/)).toBeVisible();
  await expect(
    drawer.getByRole("button", { name: "Save changes" }),
  ).toBeDisabled();
  const reload = drawer.getByRole("button", { name: "Reload plugin" });
  await expect(channel).toBeFocused();
  await page.keyboard.press("ControlOrMeta+c");
  await page.keyboard.press("Shift+Tab");
  await expect(reload).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(channel).toBeFocused();
  await page.keyboard.press("Backspace");
  await expect(channel).toHaveValue("one\ntwo");
  const discard = page.getByRole("dialog", { name: "Discard changes" });
  const confirm = discard.getByRole("button", { name: "Discard changes" });
  await reload.click();
  await discard.getByRole("button", { name: "Cancel" }).click();
  await expect(channel).toHaveValue("one\ntwo");
  await expect(token).toHaveValue("draft-replacement");
  await reload.click();
  await confirm.click();
  await expect(channel).toHaveValue("");
  await expect(token).toHaveValue("");

  await channel.focus();
  await page.keyboard.press("ControlOrMeta+v");
  await expect(channel).toHaveValue("one\ntwo");
  await token.focus();
  await page.keyboard.press("ControlOrMeta+v");
  await expect(drawer.getByRole("alert")).toContainText("Line breaks");
  await expect(token).toHaveValue("");
  await page.goBack();
  await confirm.click();
  await expect(
    page.getByRole("heading", { level: 1, name: "Overview" }),
  ).toBeVisible();
  await expect(discard).toHaveCount(0);
});

async function grantSurvivalAccess(
  request: APIRequestContext,
  origin: string,
  permission: Permission.ServerView | Permission.ServerPluginsRun,
) {
  const { csrf_token } = await loginWithApi(request);
  const headers = { "X-CSRF-Token": csrf_token, Origin: origin };
  const role = await createServerRole(request, headers, {
    name: "Survival delegates",
    permissions: [permission],
  });
  await grantServerAccess(request, headers, {
    serverID: seedServerIDs.survival,
    username: "viewer",
    roleID: role.id,
  });
}

test("a server delegate can run newly assigned manual actions without plugin management", async ({
  page,
  request,
  baseURL,
}) => {
  await grantSurvivalAccess(request, baseURL!, Permission.ServerPluginsRun);
  await openInventory(page);
  const file = packageFile(
    {
      schema: 1,
      id: "community.gamefeed",
      name: "Game feed",
      version: "1.0.0",
      api_version: 1,
      actions: [
        {
          id: "report",
          name: "Send report",
          triggers: ["manual"],
          description: "Post the server summary.",
        },
        { id: "clean", name: "Cleanup", triggers: ["schedule"] },
      ],
    },
    true,
  );
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(file);
  await install.getByRole("button", { name: "Install plugin" }).click();
  const approval = await reviewActionPlugin(page, "Game feed");
  await approval.getByRole("button", { name: "Approve and enable" }).click();
  const drawer = page.getByRole("dialog", { name: "Game feed", exact: true });
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();

  await page.goto("about:blank");
  await page.context().clearCookies();
  await loginWithApi(page.request, "viewer");
  await page.goto("/#servers/survival/console");
  await expect(
    page.getByRole("link", { name: "Plugins", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "More server actions" }).click();
  await page.getByRole("menuitem", { name: "Run plugin action" }).click();
  const dialog = page.getByRole("dialog", { name: "Run plugin action" });
  await dialog.getByRole("combobox", { name: "Plugin", exact: true }).click();
  await page.getByRole("option", { name: /Game feed/ }).click();
  await dialog.getByRole("combobox", { name: "Plugin action" }).click();
  await expect(page.getByRole("option", { name: /Cleanup/ })).toHaveCount(0);
  await page.getByRole("option", { name: /Send report/ }).click();
  await expect(dialog).toContainText("Post the server summary.");
  await screenshot(page, "server-plugin-action.png", dialog);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "server-plugin-action-mobile.png", dialog);
  await dialog.getByRole("button", { name: "Run now" }).click();
  await expect(page.getByText("Action queued.", { exact: true })).toBeVisible();
  expect((await page.request.get("/api/v1/plugins")).status()).toBe(403);
  await expect
    .poll(async () => {
      const response = await request.get(
        "/api/v1/plugins/community.gamefeed/activity?page=1&page_size=20",
      );
      const data: Paginated<PluginRun> = await response.json();
      return data.items.map(({ server_id, type, state }) => [
        server_id,
        type,
        state,
      ]);
    })
    .toEqual([["survival", "manual.report", "delivered"]]);
});

async function installPages(page: Page, news?: string) {
  await openInventory(page);
  const file = packageFile(
    {
      schema: 1,
      id: "community.gamefeed",
      name: "Game feed",
      version: "1.0.0",
      api_version: 1,
      permissions: ["ui.pages", "servers.read"],
      actions: [
        {
          id: "report",
          name: "Send report",
          description: "Notify every viewer of this server.",
          triggers: ["manual"],
        },
      ],
      pages: [
        {
          id: "news",
          name: "Community news",
          location: "sidebar",
          entry: "ui/news.html",
        },
        {
          id: "reports",
          name: "Reports",
          location: "server",
          entry: "ui/report.html",
        },
      ],
    },
    true,
    {
      "ui/news.html": Buffer.from(
        news ??
          `
        <link rel="stylesheet" href="theme.css">
        <small>WEEKLY MEETUP</small>
        <h1>Welcome to the community</h1>
        <p id="status">Join us on Friday at 20:00 UTC for our next game night.</p>
        <button id="leave">Open calendar</button>
        <script src="news.js"></script>`,
      ),
      "ui/theme.css": Buffer.from(
        `body{background:#122739;color:#eff6ff;font:16px/1.5 system-ui;margin:24px}
        h1{font-size:22px;margin:8px 0}small{color:#8ddde6;letter-spacing:1px}
        button{border:0;border-radius:6px;background:#8ddde6;color:#122739;font:bold 14px system-ui;padding:10px 16px}`,
      ),
      "ui/news.js": Buffer.from(`
        (async () => {
          let isolated = 0;
          try { void top.document; } catch { isolated++; }
          try { void localStorage.length; } catch { isolated++; }
          try { await fetch('/blocked-page-fetch'); } catch { isolated++; }
          try { await campfire.server.get(); } catch { isolated++; }
          document.getElementById("status").dataset.checks = campfire.page.id + ": " + isolated;
          document.getElementById("leave").onclick = () => location.assign("/blocked-page-navigation");
        })();`),
      "ui/report.html": Buffer.from(`
        <link rel="stylesheet" href="./theme.css">
        <small>WEEKLY REPORT</small>
        <h1 id="server"></h1>
        <p>Share this week’s activity with the community.</p>
        <button>Send report</button><p id="status"></p>
        <script>
          const result = document.getElementById('status');
          campfire.server.get().then(s => {
            document.getElementById('server').textContent = s.name + ' · ' + s.id;
          });
          const request = () => campfire.actions.run('report');
          const replay = () => request().then(() => "accepted", e => e.message);
          // Neither clicking the panel tab nor cancelling its native dialog
          // should authorize another prompt.
          replay().then(outcome => result.dataset.startup = outcome);
          document.querySelector('button').onclick = async () => {
            try {
              const queued = await request();
              if (!queued) result.dataset.replay = await replay();
              result.textContent = queued ? 'Report queued' : 'Cancelled';
            } catch { result.textContent = 'Not permitted'; }
          };
        </script>`),
    },
  );
  await page.getByRole("button", { name: "Install plugin" }).click();
  const install = page.getByRole("dialog", { name: "Install plugin" });
  await install.getByLabel("Plugin package").setInputFiles(file);
  await expect(install).toContainText("Community news");
  await expect(install).toContainText("Reports");
  await expect(page.locator("iframe")).toHaveCount(0);
  await install.getByRole("button", { name: "Install plugin" }).click();
  const approval = await reviewActionPlugin(page, "Game feed");
  await expect(approval).toContainText("isolated frame");
  await expect(approval).toContainText("all signed-in users");
  await approval.getByRole("button", { name: "Approve and enable" }).click();
  const drawer = page.getByRole("dialog", { name: "Game feed", exact: true });
  await expect(drawer.getByText("Enabled", { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
}

test("bundled plugin sidebar pages are isolated from the panel and external navigation", async ({
  page,
}) => {
  const blocked: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/blocked-page-")) blocked.push(request.url());
  });
  await installPages(page);
  await openScreen(page, "dashboard", "Overview");
  const link = page.getByRole("link", { name: /Community news/ });
  await link.click();
  await expect(page).toHaveURL(/#extension\/community\.gamefeed\/news$/);
  await expect(link).toHaveAttribute("aria-current", "page");
  const shell = page.locator('iframe[title="Community news"]');
  await expect(shell).toHaveAttribute("sandbox", "allow-scripts");
  const guest = shell.contentFrame().frameLocator("iframe");
  await expect(guest.locator("#status")).toHaveAttribute(
    "data-checks",
    "news: 4",
  );
  await expect(guest.locator("body")).toHaveCSS(
    "background-color",
    "rgb(18, 39, 57)",
  );
  await screenshot(page, "plugin-sidebar-page.png");
  await page.reload();
  await expect(guest.locator("#status")).toHaveAttribute(
    "data-checks",
    "news: 4",
  );
  await guest.getByRole("button", { name: "Open calendar" }).click();
  await expect(
    page.getByText("This plugin tried to leave its isolated page."),
  ).toBeVisible();
  expect(blocked).toEqual([]);
  await expect(shell).toHaveCount(0);
});

test("a bundled fragment link scrolls inside the plugin without leaving the panel route", async ({
  page,
}) => {
  await installPages(
    page,
    `<a href="#details">View details</a>
     <div style="height: 150vh"></div>
     <h2 id="details">Meetup details</h2>`,
  );
  await page.goto("/#extension/community.gamefeed/news");
  const guest = page
    .frameLocator('iframe[title="Community news"]')
    .frameLocator("iframe");
  const target = guest.getByRole("heading", { name: "Meetup details" });
  await expect(target).toBeAttached();
  await expect(target).not.toBeInViewport();
  await guest.getByRole("link", { name: "View details" }).click();
  await expect(target).toBeInViewport();
  await expect(page).toHaveURL(/#extension\/community\.gamefeed\/news$/);
});

test("plugin console tabs bind reads and confirmed actions to one server", async ({
  page,
  request,
  baseURL,
}) => {
  await grantSurvivalAccess(request, baseURL!, Permission.ServerView);
  await installPages(page);
  await page.goto("/#servers/survival/console");
  const tab = page.getByRole("link", { name: /Reports.*Game feed/ });
  await tab.click();
  await expect(page).toHaveURL(
    /#servers\/survival\/plugin:community\.gamefeed:reports$/,
  );
  await expect(tab).toHaveAttribute("aria-current", "page");
  const guest = page
    .frameLocator('iframe[title="Reports"]')
    .frameLocator("iframe");
  await expect(guest.locator("#server")).toHaveText(/Survival.* · survival/);
  await expect(guest.locator("#status")).toHaveAttribute(
    "data-startup",
    "unavailable",
  );
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "plugin-server-tab-mobile.png");
  const submissions: string[] = [];
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().includes("/actions/"))
      submissions.push(request.url());
  });
  const send = guest.getByRole("button", { name: "Send report" });
  await send.click();
  const confirmation = page.getByRole("dialog", { name: "Run plugin action" });
  await expect(confirmation).toContainText("Send report (report)");
  await expect(confirmation).toContainText(
    "Notify every viewer of this server.",
  );
  await expect(confirmation).toContainText("community.gamefeed");
  await expect(confirmation).toContainText("(survival)");
  await confirmation.getByRole("button", { name: "Cancel" }).click();
  await expect(guest.locator("#status")).toHaveText("Cancelled");
  await expect(guest.locator("#status")).toHaveAttribute(
    "data-replay",
    "unavailable",
  );
  await waitForRuns(page);
  await send.press("Enter");
  await confirmation.getByRole("button", { name: "Run now" }).click();
  await expect(guest.locator("#status")).toHaveText("Report queued");
  await waitForRuns(page, "delivered");

  await page.goto("about:blank");
  await page.context().clearCookies();
  await loginWithApi(page.request, "viewer");
  await page.goto("/#servers/survival/plugin:community.gamefeed:reports");
  await expect(guest.locator("#server")).toHaveText(/Survival.* · survival/);
  await send.click();
  await expect(guest.locator("#status")).toHaveText("Not permitted");
  await expect(confirmation).toHaveCount(0);
  expect(submissions).toHaveLength(1);
});

test("an expired plugin confirmation cannot queue a run and the page can retry", async ({
  page,
}) => {
  await page.clock.install();
  await installPages(page);
  await page.goto("/#servers/survival/plugin:community.gamefeed:reports");
  const guest = page
    .frameLocator('iframe[title="Reports"]')
    .frameLocator("iframe");
  const send = guest.getByRole("button", { name: "Send report" });
  await send.click();
  const confirmation = page.getByRole("dialog", { name: "Run plugin action" });
  await expect(confirmation).toBeVisible();
  await page.clock.fastForward(61000);
  await expect(confirmation).toHaveCount(0);
  await expect(page.getByText(/The plugin page timed out/)).toBeVisible();
  await expect(page.locator("iframe")).toHaveCount(0);
  await page.getByRole("button", { name: /try again/i }).click();
  await expect(send).toBeVisible();
  await expect(confirmation).toHaveCount(0);
  await waitForRuns(page);
});

test("an open tab follows server renames and drops pending confirmation on revocation", async ({
  page,
}) => {
  await page.clock.install();
  await installPages(page);
  await page.goto("/#servers/survival/plugin:community.gamefeed:reports");
  const guest = page
    .frameLocator('iframe[title="Reports"]')
    .frameLocator("iframe");
  await expect(guest.locator("#server")).toHaveText(/Survival.* · survival/);
  await guest.getByRole("button", { name: "Send report" }).click();
  const confirmation = page.getByRole("dialog", { name: "Run plugin action" });
  await expect(confirmation).toContainText(/Survival.* \(survival\)/);
  await page.route("**/api/v1/servers/survival", async (route) => {
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: { ...(await response.json()), name: "New world" },
    });
  });
  await page.clock.fastForward(11000);
  await expect(confirmation).toContainText("New world (survival)");
  await confirmation.getByRole("button", { name: "Cancel" }).click();
  await expect(
    page.getByRole("heading", { level: 1, name: "New world" }),
  ).toBeVisible();
  await expect(guest.locator("#status")).toHaveText("Cancelled");
  await guest.getByRole("button", { name: "Send report" }).click();
  await expect(confirmation).toContainText("New world (survival)");

  const { csrf_token } = await readAuthenticatedSession(
    await page.request.get("/api/v1/auth/session"),
  );
  const url = "/api/v1/plugins/community.gamefeed";
  const plugin: Plugin = await (await page.request.get(url)).json();
  const disabled = await page.request.post(`${url}/disable`, {
    headers: {
      "X-CSRF-Token": csrf_token,
      "If-Match": `"${plugin.revision}"`,
      Origin: new URL(page.url()).origin,
    },
    data: {},
  });
  expect(disabled.ok()).toBeTruthy();
  await page.clock.fastForward(31000);
  await expect(confirmation).toHaveCount(0);
  await expect(page.getByText("Plugin page unavailable.")).toBeVisible();
  await expect(page.locator("iframe")).toHaveCount(0);
  await waitForRuns(page);
});

test("non-administrators cannot open the plugin inventory by link or URL", async ({
  page,
}) => {
  await login(page, "viewer");
  await expect(
    page.getByRole("link", { name: "Plugins", exact: true }),
  ).toHaveCount(0);
  await page.goto("/#plugins");
  await expect(
    page.getByRole("heading", { name: "You do not have access to this page" }),
  ).toBeVisible();
  expect((await page.request.get("/api/v1/plugins")).status()).toBe(403);
  const options = "/api/v1/plugins/actions/options?server_id=survival";
  expect((await page.request.get(options)).status()).toBe(403);
});
