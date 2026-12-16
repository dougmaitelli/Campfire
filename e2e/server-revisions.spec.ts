import { test, expect, screenshot } from "./fixtures";
import { readAuthenticatedSession } from "./auth";
import { expandServerUpdates, login, openServerTab } from "./screens";
import type { Ember } from "../web/src/contracts/ember";

import type { Server } from "../web/src/api/servers";
import type { RuntimeStatus } from "../web/src/api/runtime";

test("save-path-only Ember updates apply immediately without a restart notice", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  const { csrf_token } = await readAuthenticatedSession(
    await page.request.get("/api/v1/auth/session"),
  );
  const headers = {
    "X-CSRF-Token": csrf_token,
    Origin: "http://127.0.0.1:8099",
  };
  const server = (await (
    await page.request.get("/api/v1/servers/survival")
  ).json()) as Server;
  const ember = (await (
    await page.request.get(`/api/v1/embers/${server.ember_id}`)
  ).json()) as Ember;
  const update = await page.request.put(`/api/v1/embers/${ember.id}`, {
    headers,
    data: {
      ...ember,
      savedata_paths: [{ path: "new-save-directory", required: false }],
    },
  });
  expect(update.ok(), await update.text()).toBeTruthy();
  const current = await page.request.get("/api/v1/servers/survival");
  expect(current.ok(), await current.text()).toBeTruthy();
  expect(await current.json()).toMatchObject({
    savedata_available: true,
    ember_review_required: false,
    deployment_sync_required: false,
    ember_update_available: false,
  });
  await page.reload();
  await expect(
    page.getByRole("region", { name: "Console output", exact: true }),
  ).toBeVisible();
  const status = (await (
    await page.request.get("/api/v1/servers/survival/status")
  ).json()) as RuntimeStatus;
  expect(status.state).toBe("running");
  expect(status.restart_required).toBe(false);
  await expect(page.getByText("Restart required", { exact: true })).toHaveCount(
    0,
  );
});

test("reviewing an Ember can publish one or both newly declared UDP ports", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  const { csrf_token } = await readAuthenticatedSession(
    await page.request.get("/api/v1/auth/session"),
  );
  await page.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Start", exact: true }),
  ).toBeEnabled();
  const serverURL = "/api/v1/servers/survival";
  const server = (await (await page.request.get(serverURL)).json()) as Server;
  const url = `/api/v1/embers/${server.ember_id}`;
  const ember = (await (await page.request.get(url)).json()) as Ember;
  const updated = await page.request.put(url, {
    headers: { "X-CSRF-Token": csrf_token, Origin: "http://127.0.0.1:8099" },
    data: {
      ...ember,
      images: { Updated: "example/game:updated" },
      required_ports: [
        { container: 2456, protocol: "udp", primary: true },
        { container: 2457, protocol: "udp" },
      ],
    },
  });
  expect(updated.ok(), await updated.text()).toBeTruthy();
  await page.reload();
  await expandServerUpdates(page);
  await page
    .getByRole("button", { name: "Review Ember update", exact: true })
    .click();
  const editor = page.getByRole("dialog", {
    name: "Update Ember",
    exact: true,
  });
  const resources = editor.getByRole("button", {
    name: "Resources & ports",
    exact: true,
  });
  await resources.click();
  await editor.getByRole("button", { name: "Remove mapping 1" }).click();
  const add = editor.getByRole("button", { name: "Add mapping" });
  async function addPort(index: number, container: number, host: number) {
    await add.click();
    const target = editor
      .getByLabel("Container port", { exact: true })
      .nth(index);
    const allocation = editor
      .getByLabel("Host port", { exact: true })
      .nth(index);
    await expect(target).toHaveValue("");
    await expect(editor.getByRole("alert")).toHaveCount(0);
    await expect(target).not.toHaveAttribute("aria-invalid", "true");
    await expect(allocation).toHaveText("Select host port");
    await editor
      .getByRole("button", { name: "Show Ember ports" })
      .nth(index)
      .click();
    const choices = editor.getByRole("listbox", { name: "Show Ember ports" });
    await expect(choices.getByRole("option")).toHaveCount(2);
    if (index === 0) {
      await choices
        .getByRole("option", { name: new RegExp(`^${container}/udp`) })
        .click();
      await expect(target).toHaveValue(`${container}/udp`);
      await target.press("ArrowDown");
      await target.press("ArrowDown");
      await target.press("Enter");
      await expect(target).toHaveValue("2457/udp");
      await target.fill(`${container}/udp`);
    } else {
      await target.fill("32001");
      await expect(choices).toContainText("Type a custom port");
      await target.press("Escape");
      await expect(target).toHaveValue("32001");
      await target.fill(`${container}`);
    }
    await target.press("Escape");
    await expect(choices).toBeHidden();
    await expect(target).toHaveAccessibleDescription(/Changed|Added/);
    await allocation.click();
    await page
      .getByRole("option", { name: new RegExp(`${host} / UDP$`) })
      .click();
    // Wait for the host selector to restore focus before typing in another field.
    // Otherwise its deferred focus restoration can dismiss the container-port popup.
    await expect(allocation).toBeFocused();
  }
  await addPort(0, 2456, 25565);
  const review = editor.getByRole("button", { name: "Review", exact: true });
  await review.click();
  await expect(
    editor.getByRole("button", { name: "Update Ember", exact: true }),
  ).toBeEnabled();
  await resources.click();
  await addPort(1, 2457, 25566);
  const secondTarget = editor
    .getByLabel("Container port", { exact: true })
    .nth(1);
  await secondTarget.fill("2456/udp");
  await secondTarget.press("Escape");
  await expect(secondTarget).toHaveAccessibleDescription(/already mapped/);
  await expect(editor.getByRole("alert")).toHaveCount(0);
  await expect(review).toBeDisabled();
  await expect(secondTarget).toBeVisible();
  await secondTarget.fill("2457/udp");
  await secondTarget.press("Escape");
  await review.click();
  await editor
    .getByRole("button", { name: "Update Ember", exact: true })
    .click();
  await expect(editor).toHaveCount(0);
  const saved = (await (await page.request.get(serverURL)).json()) as Server;
  expect(saved.ports.map((p) => [p.container_port, p.protocol])).toEqual([
    [2456, "udp"],
    [2457, "udp"],
  ]);
  expect(new Set(saved.ports.map((p) => p.host_port)).size).toBe(2);
});

test("an older metadata poll cannot overwrite a newly saved server", async ({
  page,
}) => {
  test.setTimeout(45_000);
  await login(page);
  await openServerTab(page, "console", "Console");
  let captured!: () => void;
  const capture = new Promise<void>((resolve) => {
    captured = resolve;
  });
  let release!: () => void;
  const released = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/v1/servers/survival", async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    const response = await route.fetch();
    captured();
    await released;
    await route.fulfill({ response });
  });
  try {
    await capture;
    await page
      .getByRole("button", { name: "More server actions", exact: true })
      .click();
    await page
      .getByRole("menuitem", { name: "Edit server", exact: true })
      .click();
    const editor = page.getByRole("dialog", {
      name: "Edit server",
      exact: true,
    });
    await editor
      .getByLabel("Server name", { exact: true })
      .fill("Latest Survival");
    await editor.getByRole("button", { name: "Review", exact: true }).click();
    await editor
      .getByRole("button", { name: "Save changes", exact: true })
      .click();
    await expect(editor).toHaveCount(0);
    const stale = page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/v1/servers/survival") &&
        response.request().method() === "GET",
    );
    release();
    await (await stale).finished();
    await page.evaluate(
      () =>
        new Promise<void>((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        ),
    );
    await expect(
      page.getByRole("heading", {
        name: "Latest Survival",
        exact: true,
        level: 1,
      }),
    ).toBeVisible({ timeout: 1000 });
  } finally {
    release();
  }
});

test("pending deployment sync is distinct from Ember value review", async ({
  page,
}) => {
  await login(page);
  let pending = true;
  const actions: string[] = [];
  page.on("request", (request) => {
    if (request.method() === "POST" && request.url().endsWith("/actions"))
      actions.push(request.url());
  });
  await page.route("**/api/v1/servers/survival", async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    const response = await route.fetch();
    await route.fulfill({
      response,
      json: {
        ...(await response.json()),
        ember_review_required: false,
        deployment_sync_required: pending,
        ember_update_available: pending,
      },
    });
  });
  await page.route(
    "**/api/v1/servers/survival/configuration",
    async (route) => {
      pending = false;
      await route.continue();
    },
  );
  await openServerTab(page, "console", "Console");
  await expandServerUpdates(page);
  const notice = page
    .getByRole("listitem")
    .filter({ hasText: "Deployment sync pending" });
  await expect(notice).toBeVisible();
  await expect(notice).toContainText(
    "Send saved settings to Spark. Container changes apply on restart.",
  );
  await expect(
    notice.getByRole("button", { name: "Sync deployment", exact: true }),
  ).toBeEnabled();
  await page
    .getByRole("button", { name: "More server actions", exact: true })
    .click();
  await expect(
    page.getByRole("menuitem", { name: "Update Ember", exact: true }),
  ).toHaveCount(0);
  await page
    .getByRole("menuitem", { name: "Sync deployment", exact: true })
    .click();
  await expect(notice).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(actions).toEqual([]);
});

for (const mobile of [false, true]) {
  test(`running Ember updates and pending restarts (${mobile ? "mobile" : "desktop"})`, async ({
    page,
  }) => {
    test.setTimeout(60_000);
    await login(page);
    await openServerTab(page, "console", "Console");
    if (mobile) await page.setViewportSize({ width: 390, height: 844 });
    const session = await readAuthenticatedSession(
      await page.request.get("/api/v1/auth/session"),
    );
    const headers = {
      "X-CSRF-Token": session.csrf_token,
      Origin: "http://127.0.0.1:8099",
    };
    const server = (await (
      await page.request.get("/api/v1/servers/survival")
    ).json()) as Server;
    const ember = (await (
      await page.request.get(`/api/v1/embers/${server.ember_id}`)
    ).json()) as Ember;
    const update = await page.request.put(`/api/v1/embers/${ember.id}`, {
      headers,
      data: {
        ...ember,
        startup: `${ember.startup} # updated`,
        images: { "Java 25": "ghcr.io/ptero-eggs/yolks:java_25" },
        variables: [
          ...(ember.variables ?? []).map((variable) =>
            variable.name === "INSTALL_CHANNEL"
              ? { ...variable, default: "preview" }
              : variable.name === "MC_VERSION"
                ? { ...variable, default: "1.21.4" }
                : variable,
          ),
          {
            name: "ENABLE_CROSSPLAY",
            default: "1",
            required: false,
            editable: true,
            validation: { type: "boolean" },
          },
        ],
        savedata_paths: [{ path: "new-save-directory", required: false }],
      },
    });
    expect(update.ok(), await update.text()).toBeTruthy();
    // The open page discovers a manual definition edit through metadata polling.
    await expandServerUpdates(page);
    const notice = page
      .getByRole("listitem")
      .filter({ hasText: "Ember update available" });
    await expect(notice).toBeVisible({ timeout: 15_000 });
    const suffix = mobile ? "-mobile" : "";
    await screenshot(page, `server-ember-update${suffix}.png`, notice);
    await page.getByRole("button", { name: "More server actions" }).click();
    await page.getByRole("menuitem", { name: "Update runtime image" }).click();
    const runtimeDialog = page.getByRole("dialog");
    await expect(runtimeDialog).toContainText("last deployed configuration");
    await expect(
      runtimeDialog.getByRole("button", {
        name: "Update runtime image",
        exact: true,
      }),
    ).toBeEnabled();
    await runtimeDialog.getByRole("button", { name: "Cancel" }).click();
    await page
      .getByRole("button", { name: "More server actions", exact: true })
      .click();
    await expect(
      page.getByRole("menuitem", { name: "Update Ember", exact: true }),
    ).toBeEnabled();
    await page.keyboard.press("Escape");
    const actions: string[] = [];
    page.on("request", (request) => {
      if (
        request.method() === "POST" &&
        request.url().endsWith("/servers/survival/actions")
      )
        actions.push(request.postData() ?? "");
    });
    await notice
      .getByRole("button", { name: "Review Ember update", exact: true })
      .click();
    const editor = page.getByRole("dialog", {
      name: "Update Ember",
      exact: true,
    });
    await expect(
      editor.getByText("Changes are saved without stopping the server.", {
        exact: false,
      }),
    ).toBeVisible();
    await expect(
      editor.getByRole("combobox", { name: "Image", exact: true }),
    ).toHaveAccessibleDescription("Changed");
    // The inherited startup changed in the Ember, but there is no saved override change.
    await expect(
      editor.getByLabel("Startup command text", { exact: true }),
    ).not.toHaveAccessibleDescription(/Changed/);
    await expect(
      editor.getByRole("button", { name: "General", exact: true }),
    ).toHaveAccessibleDescription("Contains changes");
    await expect(
      editor.getByRole("button", { name: "Variables", exact: true }),
    ).toHaveAccessibleDescription("Contains changes");
    await expect(
      editor.getByRole("button", { name: "Resources & ports", exact: true }),
    ).not.toHaveAccessibleDescription("Contains changes");
    await screenshot(page, `server-ember-revision${suffix}.png`, editor);
    await editor
      .getByRole("button", { name: "Variables", exact: true })
      .click();
    await expect(
      editor.getByLabel("INSTALL_CHANNEL", { exact: true }),
    ).toHaveAccessibleDescription(/Changed/);
    await expect(
      editor.getByLabel("INSTALL_CHANNEL", { exact: true }),
    ).toHaveValue("preview");
    await expect(
      editor.getByRole("switch", { name: "ENABLE_CROSSPLAY", exact: true }),
    ).toHaveAccessibleDescription("Added");
    await expect(
      editor.getByLabel("MC_VERSION", { exact: true }),
    ).not.toHaveAccessibleDescription(/Changed/);
    await expect(editor.getByLabel("MC_VERSION", { exact: true })).toHaveValue(
      "latest",
    );
    await editor.getByRole("button", { name: "General", exact: true }).click();
    await editor
      .getByLabel("Startup command text", { exact: true })
      .fill("java -jar custom.jar");
    await expect(
      editor.getByLabel("Startup command text", { exact: true }),
    ).toHaveAccessibleDescription(/Changed/);
    await editor
      .getByRole("button", { name: "Use Ember default", exact: true })
      .click();
    await expect(
      editor.getByLabel("Startup command text", { exact: true }),
    ).not.toHaveAccessibleDescription(/Changed/);
    await editor
      .getByLabel("Server name", { exact: true })
      .fill("Temporary name");
    await expect(
      editor.getByLabel("Server name", { exact: true }),
    ).toHaveAccessibleDescription("Changed");
    await editor.getByLabel("Server name", { exact: true }).fill("Survival");
    await expect(
      editor.getByLabel("Server name", { exact: true }),
    ).not.toHaveAccessibleDescription("Changed");
    await editor
      .getByRole("button", { name: "Resources & ports", exact: true })
      .click();
    const cpu = editor.getByRole("spinbutton", {
      name: "CPU cores",
      exact: true,
    });
    await cpu.fill("1");
    await cpu.press("ArrowUp");
    await expect(cpu).toHaveValue("2");
    await cpu.press("ArrowDown");
    await expect(cpu).toHaveValue("1");
    await cpu.fill("3");
    await expect(cpu).toHaveAccessibleDescription("Changed");
    await editor.getByRole("button", { name: "Review", exact: true }).click();
    await expect(editor.getByText("Changed", { exact: true })).toHaveCount(3);
    await expect(editor.getByText("Added", { exact: true })).toHaveCount(1);
    if (!mobile)
      await screenshot(page, "server-ember-revision-review.png", editor);
    await editor
      .getByRole("button", { name: "Update Ember", exact: true })
      .click();
    await expect(editor).toHaveCount(0);
    await expect(notice).toHaveCount(0);
    const pending = page
      .getByRole("listitem")
      .filter({ hasText: "Restart required" });
    await expect(pending).toBeVisible();
    await screenshot(page, `server-restart-required${suffix}.png`, pending);
    expect(actions).toEqual([]);
    const running = (await (
      await page.request.get("/api/v1/servers/survival/status")
    ).json()) as RuntimeStatus;
    expect(running.state).toBe("running");
    await page.reload();
    await expandServerUpdates(page);
    await expect(pending).toBeVisible();
    await pending
      .getByRole("button", { name: "Restart server", exact: true })
      .click();
    await expect(pending).toHaveCount(0, { timeout: 20_000 });
    const saved = (await (
      await page.request.get("/api/v1/servers/survival")
    ).json()) as Server;
    const applied = (await (
      await page.request.get("/api/v1/servers/survival/status")
    ).json()) as RuntimeStatus;
    expect(applied.restart_required).toBe(false);
    expect(saved.ember_update_available).toBe(false);
  });
}

test("renaming a legacy server sends both unchanged target aliases", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  const original = (await (
    await page.request.get("/api/v1/servers/survival")
  ).json()) as Server;
  const ports = [
    ...original.ports,
    { ...original.ports[0]!, host_port: 25599 },
  ];
  await page.route("**/api/v1/servers", async (route) => {
    const response = await route.fetch();
    const servers = (await response.json()) as Server[];
    await route.fulfill({
      response,
      json: servers.map((s) => (s.id === original.id ? { ...s, ports } : s)),
    });
  });
  await page.route("**/api/v1/servers/survival", async (route) => {
    await route.fulfill({
      json: {
        ...original,
        ...(route.request().method() === "PUT"
          ? route.request().postDataJSON()
          : {}),
        ports,
      },
    });
  });
  await page
    .getByRole("button", { name: "More server actions", exact: true })
    .click();
  await page
    .getByRole("menuitem", { name: "Edit server", exact: true })
    .click();
  const editor = page.getByRole("dialog", { name: "Edit server", exact: true });
  await editor
    .getByLabel("Server name", { exact: true })
    .fill("Renamed legacy server");
  await editor.getByRole("button", { name: "Review", exact: true }).click();
  const saving = page.waitForRequest(
    (r) => r.url().endsWith("/api/v1/servers/survival") && r.method() === "PUT",
  );
  await editor
    .getByRole("button", { name: "Save changes", exact: true })
    .click();
  expect((await saving).postDataJSON()).toMatchObject({
    name: "Renamed legacy server",
    ports,
  });
});

test("ordinary runtime edits request a restart and metadata edits do not", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  async function openEditor() {
    await page
      .getByRole("button", { name: "More server actions", exact: true })
      .click();
    await page
      .getByRole("menuitem", { name: "Edit server", exact: true })
      .click();
    return page.getByRole("dialog", { name: "Edit server", exact: true });
  }
  let editor = await openEditor();
  await editor
    .getByLabel("Server name", { exact: true })
    .fill("Renamed Survival");
  await editor.getByRole("button", { name: "Review", exact: true }).click();
  await editor
    .getByRole("button", { name: "Save changes", exact: true })
    .click();
  await expect(editor).toHaveCount(0);
  const pending = page.getByText("Restart required", { exact: true });
  await expect(pending).toHaveCount(0);
  editor = await openEditor();
  const command = editor.getByLabel("Startup command text", { exact: true });
  const originalCommand = await command.inputValue();
  await command.fill("sleep 4000");
  await editor
    .getByRole("button", { name: "Use Ember default", exact: true })
    .click();
  await expect(command).toHaveValue(originalCommand);
  await command.fill("sleep 4000");
  await editor.getByRole("button", { name: "Review", exact: true }).click();
  await editor
    .getByRole("button", { name: "Save changes", exact: true })
    .click();
  await expect(editor).toHaveCount(0);
  await expandServerUpdates(page);
  await expect(pending).toBeVisible();
});
