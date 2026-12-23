import { test, expect, screenshot } from "./fixtures";
import { loginWithApi, readAuthenticatedSession } from "./auth";
import type { Role } from "../web/src/api/access";
import type { Server } from "../web/src/api/servers";
import type { MonitoringSnapshot } from "../web/src/api/monitoring";
import { Permission } from "../web/src/contracts/permissions";
import { login, openServerTab, openScreen, inspectServer } from "./screens";

test("admin can open panel release notes from desktop and mobile navigation", async ({
  page,
}) => {
  await page.route("**/api/v1/panel/update-status", (route) =>
    route.fulfill({ json: { available_version: "v1.2.3" } }),
  );
  await login(page);
  const release = page.getByRole("link", { name: /v1\.2\.3/ });
  await expect(release).toBeInViewport();
  await expect(release).toHaveAttribute(
    "href",
    "https://github.com/dougmaitelli/Campfire/releases/tag/v1.2.3",
  );
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Open navigation" }).click();
  await expect(release).toBeInViewport();
});

test("the installed changelog opens once, independently of available updates", async ({
  page,
}) => {
  let acknowledged = false;
  let tab: string | undefined;
  await page.route("**/api/v1/panel/changelog", (route) => {
    const request = route.request();
    if (acknowledged) {
      expect(request.method()).toBe("POST");
      return route.fulfill({ status: 204 });
    }
    const body = request.postDataJSON();
    tab ??= body.tab;
    expect(tab).toBeTruthy();
    expect(body).toEqual({ version: "v1.0.0", tab });
    if (request.method() === "PUT") {
      acknowledged = true;
      return route.fulfill({ status: 204 });
    }
    expect(request.method()).toBe("POST");
    return route.fulfill({
      json: {
        version: "v1.0.0",
        refresh_after: 60,
        sections: [
          {
            title: "Features",
            changes: [
              "Review plugin updates before installing a new version",
              "Show server activity and related notifications together",
            ],
          },
          {
            title: "Bug Fixes",
            changes: ["Keep pagination controls aligned on narrow screens"],
          },
        ],
      },
    });
  });
  await loginWithApi(page.request);
  await page.goto("/#jobs");
  const dialog = page.getByRole("dialog", {
    name: "What’s new in Campfire v1.0.0",
  });
  await expect(dialog.getByText("Features")).toBeVisible();
  await expect(dialog.getByText(/Keep pagination/)).toBeVisible();
  await expect(
    dialog.getByRole("link", { name: "Read release notes" }),
  ).toHaveAttribute(
    "href",
    "https://github.com/dougmaitelli/Campfire/releases/tag/v1.0.0",
  );
  await screenshot(page, "panel-changelog.png", dialog);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "panel-changelog-mobile.png", dialog);
  await page.reload();
  await expect(dialog).toBeVisible();
  expect(acknowledged).toBe(false);
  const dismissal = page.waitForResponse(
    (response) =>
      response.url().endsWith("/api/v1/panel/changelog") &&
      response.request().method() === "PUT",
  );
  await dialog.getByRole("button", { name: "Got it" }).click();
  expect((await dismissal).status()).toBe(204);
  await expect(dialog).toBeHidden();
  await expect(page).toHaveURL(/#jobs$/);
  const repeat = page.waitForResponse("**/api/v1/panel/changelog");
  await page.reload();
  expect((await repeat).status()).toBe(204);
  await expect(dialog).toBeHidden();
});

for (const action of ["Close", "Escape"]) {
  test(`changelog acknowledges ${action} even without bundled notes`, async ({
    page,
  }) => {
    await page.route("**/api/v1/panel/changelog", (route) =>
      route.request().method() === "PUT"
        ? route.fulfill({ status: 204 })
        : route.fulfill({ json: { version: "v1.0.0", refresh_after: 60 } }),
    );
    await login(page);
    const dialog = page.getByRole("dialog", { name: /What’s new/ });
    await expect(dialog.getByText(/Campfire has been updated/)).toBeVisible();
    const dismissal = page.waitForRequest(
      (request) =>
        request.method() === "PUT" &&
        request.url().endsWith("/api/v1/panel/changelog"),
    );
    if (action === "Escape") await page.keyboard.press("Escape");
    else await dialog.getByRole("button", { name: "Close" }).click();
    expect((await dismissal).postDataJSON().version).toBe("v1.0.0");
    await expect(dialog).toBeHidden();
  });
}

test("short desktop navigation scrolls without moving the account controls", async ({
  page,
}) => {
  await login(page);
  await page.setViewportSize({ width: 1024, height: 600 });
  const nav = page.getByRole("navigation", { name: "Main navigation" });
  const last = nav.getByRole("link").last();
  const account = page.locator(".sidebar-footer .account-trigger:visible");
  await expect(account).toBeInViewport({ ratio: 1 });
  await last.focus();
  await expect(last).toBeInViewport({ ratio: 0.99 });
  await expect(account).toBeInViewport({ ratio: 1 });
});

for (const admin of [true, false]) {
  test(`empty dashboard setup links respect page access (admin: ${admin})`, async ({
    page,
  }) => {
    await login(page, admin ? "admin" : "viewer");
    if (!admin) {
      await page.route("**/api/v1/auth/session", async (route) => {
        const response = await route.fetch();
        const session = await readAuthenticatedSession(response);
        await route.fulfill({
          response,
          json: {
            ...session,
            permissions: [
              Permission.SparksManage,
              Permission.EmbersManage,
              Permission.ServersCreate,
            ],
          },
        });
      });
    }
    await page.route("**/api/v1/servers", (route) =>
      route.fulfill({ json: [] }),
    );
    await page.route("**/api/v1/monitoring", async (route) => {
      const response = await route.fetch();
      const snapshot = (await response.json()) as MonitoringSnapshot;
      await route.fulfill({
        response,
        json: { ...snapshot, servers: [], sparks: [] },
      });
    });
    await page.reload();

    const main = page.getByRole("main");
    if (admin) {
      await expect(
        main.getByRole("link", { name: "Add Spark" }),
      ).toHaveAttribute("href", "#sparks");
      await expect(
        main.getByRole("link", { name: "Import an Ember" }),
      ).toHaveAttribute("href", "#embers");
    } else {
      await expect(main.getByText(/Ask an administrator/)).toBeVisible();
      await expect(
        main.locator('a[href="#sparks"], a[href="#embers"]'),
      ).toHaveCount(0);
      await expect(
        main.getByRole("link", { name: "Go to servers" }),
      ).toHaveAttribute("href", "#servers");
    }
  });
}

test("overview and server lists poll one aggregate runtime endpoint", async ({
  page,
}) => {
  const individual: string[] = [];
  page.on("request", (request) => {
    if (
      /\/api\/v1\/servers\/[^/]+\/status$/.test(new URL(request.url()).pathname)
    )
      individual.push(request.url());
  });
  await login(page);
  const snapshot = page.waitForResponse((response) =>
    response.url().endsWith("/api/v1/servers/status"),
  );
  await openScreen(page, "servers", "Servers");
  expect((await snapshot).ok()).toBeTruthy();
  expect(individual).toEqual([]);
});

for (const mobile of [false, true]) {
  test(`returning to Servers after opening a console from Overview shows the list (${mobile ? "mobile" : "desktop"})`, async ({
    page,
  }) => {
    await login(page);
    if (mobile) await page.setViewportSize({ width: 390, height: 844 });
    async function navigate(label: string) {
      if (mobile)
        await page
          .getByRole("button", { name: "Open navigation", exact: true })
          .click();
      await page
        .getByRole("navigation", { name: "Main navigation", exact: true })
        .getByRole("link", { name: label, exact: true })
        .click();
      await expect(
        page.getByRole("heading", { name: label, exact: true, level: 1 }),
      ).toBeVisible();
    }

    for (const [destination, heading] of [
      ["schedules", "Schedules"],
      ["sparks", "Sparks"],
    ] as const) {
      await navigate("Overview");
      await page
        .getByRole("button", { name: "Open Survival", exact: true })
        .click();
      await expect(page).toHaveURL(/#servers\/survival\/console$/);
      await expect(
        page.getByRole("region", { name: "Console output", exact: true }),
      ).toBeVisible();

      await navigate(heading);
      await navigate("Servers");
      await expect(page).toHaveURL(/#servers$/);
      await expect(
        page.getByRole("table", { name: "Game servers", exact: true }),
      ).toBeVisible();
      await expect(
        page.getByRole("region", { name: "Console output", exact: true }),
      ).toHaveCount(0);

      await page.goBack();
      await expect(page).toHaveURL(new RegExp(`#${destination}$`));
      await expect(
        page.getByRole("heading", { name: heading, exact: true, level: 1 }),
      ).toBeVisible();
      await page.goForward();
      await expect(page).toHaveURL(/#servers$/);
      await expect(
        page.getByRole("table", { name: "Game servers", exact: true }),
      ).toBeVisible();
      await expect(
        page.getByRole("region", { name: "Console output", exact: true }),
      ).toHaveCount(0);
    }
  });
}

test("unsaved file edits can block or allow navigation", async ({ page }) => {
  await login(page);
  await openServerTab(page, "files", "Files");
  await page
    .getByRole("button", { name: "server.properties", exact: true })
    .click();
  const editor = page.getByRole("textbox", {
    name: "/server.properties",
    exact: true,
  });
  const original = await editor.inputValue();
  const changed = original + "\n# unsaved changes";
  await editor.fill(changed);
  await expect(
    page.getByRole("status").filter({ hasText: "Unsaved changes" }),
  ).toBeVisible();
  const schedules = page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("link", { name: "Schedules", exact: true });
  const discard = page.getByRole("dialog", {
    name: "Discard unsaved file changes?",
    exact: true,
  });
  await schedules.click();
  await expect(discard).toBeVisible();
  await screenshot(page, "confirmation-discard-file.png", discard);
  await discard.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(page).toHaveURL(/#servers\/survival\/files$/);
  await expect(editor).toHaveValue(changed);

  await schedules.click();
  await expect(discard).toBeVisible();
  await page.evaluate(() => {
    window.location.hash = "servers";
  });
  await expect(page).toHaveURL(/#servers\/survival\/files$/);
  await discard
    .getByRole("button", { name: "Discard changes", exact: true })
    .click();
  await expect(editor).toHaveValue(changed);
  await expect(page).toHaveURL(/#servers\/survival\/files$/);

  await schedules.click();
  await expect(discard).toBeVisible();
  await page.setViewportSize({ width: 320, height: 844 });
  await discard
    .getByRole("button", { name: "Discard changes", exact: true })
    .click();
  await expect(page).toHaveURL(/#schedules$/);
  await expect(
    page.getByRole("heading", { name: "Schedules", exact: true, level: 1 }),
  ).toBeVisible();
  await page.goto("/#servers/survival/files");
  await page
    .getByRole("button", { name: "server.properties", exact: true })
    .click();
  await expect(editor).toHaveValue(original);
  await editor.fill(changed);
  const back = page.getByRole("button", { name: "Back to files", exact: true });
  await back.click();
  await discard.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(editor).toHaveValue(changed);
  await back.click();
  await discard
    .getByRole("button", { name: "Discard changes", exact: true })
    .click();
  await expect(editor).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "server.properties", exact: true }),
  ).toBeVisible();
});

for (const [screen, heading] of [
  ["dashboard", "Overview"],
  ["servers", "Servers"],
] as const) {
  test(`${heading} rows open the console with desktop-only quick power controls`, async ({
    page,
  }) => {
    await login(page);
    await openScreen(page, screen, heading);
    const row = page.getByRole("row").filter({
      has: page.getByRole("button", { name: "Open Survival", exact: true }),
    });
    for (const width of [1400, 1000, 390]) {
      await page.setViewportSize({ width, height: 900 });
      for (const action of ["Start", "Stop", "Restart"]) {
        const control = row.getByRole("button", {
          name: `${action} Survival`,
          exact: true,
        });
        if (width === 390) await expect(control).toBeHidden();
        else await expect(control).toBeVisible();
      }
      if (screen === "servers") {
        const address = row.getByText("0.0.0.0", { exact: true });
        if (width === 390) await expect(address).toBeHidden();
        else await expect(address).toBeVisible();
      }
      await expect(
        row.getByRole("link", {
          name: "Open console for Survival",
          exact: true,
        }),
      ).toHaveCount(0);
    }
    await row
      .getByRole("button", { name: "Open Survival", exact: true })
      .press("Enter");
    await expect(page).toHaveURL(/#servers\/survival\/console$/);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(
      page.getByRole("region", { name: "Console output", exact: true }),
    ).toBeVisible();
    for (const width of [390, 1000, 1400]) {
      await page.setViewportSize({ width, height: 900 });
      for (const action of ["Start", "Stop", "Restart"])
        await expect(
          page.getByRole("button", { name: action, exact: true }),
        ).toBeVisible();
    }
  });
}

test("server page actions edit configuration directly and keep the console open", async ({
  page,
}) => {
  await login(page);
  await openServerTab(page, "console", "Console");
  await page
    .getByRole("button", { name: "More server actions", exact: true })
    .click();
  await expect(
    page
      .getByRole("menu", { name: "More server actions", exact: true })
      .getByRole("menuitem")
      .last(),
  ).toHaveText("Delete");
  await page
    .getByRole("menuitem", { name: "Edit server", exact: true })
    .click();
  const editor = page.getByRole("dialog", { name: "Edit server", exact: true });
  await expect(page.getByRole("dialog")).toHaveCount(1);
  await editor
    .getByLabel("Server name", { exact: true })
    .fill("Updated Survival");
  await editor.getByRole("button", { name: "Review", exact: true }).click();
  await editor
    .getByRole("button", { name: "Save changes", exact: true })
    .click();
  await expect(editor).toHaveCount(0);
  await expect(page).toHaveURL(/#servers\/survival\/console$/);
  await expect(
    page.getByRole("heading", {
      level: 1,
      name: "Updated Survival",
      exact: true,
    }),
  ).toBeVisible();
});

for (const allowed of [false, true]) {
  test(`server drawer console shortcut respects console-read access ${allowed}`, async ({
    page,
  }) => {
    await login(page);
    await page.route("**/api/v1/servers/survival", async (route) => {
      const response = await route.fetch();
      const server = (await response.json()) as Server;
      await route.fulfill({
        response,
        json: {
          ...server,
          permissions: [
            "server.view",
            ...(allowed ? ["server.console.read"] : []),
          ],
          can_manage_access: false,
        },
      });
    });
    await inspectServer(page);
    const drawer = page.getByRole("dialog", { name: "Server", exact: true });
    const consoleLink = drawer.getByRole("link", {
      name: "Open console for Survival",
      exact: true,
    });
    if (allowed) {
      await expect(consoleLink).toBeVisible();
      await consoleLink.click();
      await expect(drawer).toHaveCount(0);
      await expect(
        page.getByRole("region", { name: "Console output", exact: true }),
      ).toBeVisible();
    } else {
      await expect(consoleLink).toHaveCount(0);
      await drawer
        .getByRole("button", { name: "Close", exact: true })
        .first()
        .click();
      await expect(page).toHaveURL(/#schedules$/);
    }
  });
}

test("view-only server rows hide power actions and fall back to an allowed tab", async ({
  page,
  request,
  baseURL,
}) => {
  await login(page, "viewer");
  const { csrf_token } = await loginWithApi(request);
  const headers = { "X-CSRF-Token": csrf_token, Origin: baseURL! };
  const roleResponse = await request.post("/api/v1/roles", {
    headers,
    data: {
      name: "Overview only",
      scope: "server",
      permissions: ["server.view"],
    },
  });
  expect(roleResponse.ok()).toBeTruthy();
  const role = (await roleResponse.json()) as Role;
  expect(
    (
      await request.post("/api/v1/servers/survival/members", {
        headers,
        data: { username: "viewer", role_id: role.id },
      })
    ).ok(),
  ).toBeTruthy();
  await page.reload();
  for (const [screen, heading] of [
    ["dashboard", "Overview"],
    ["servers", "Servers"],
  ] as const) {
    await openScreen(page, screen, heading);
    const row = page.getByRole("row").filter({
      has: page.getByRole("button", { name: "Open Survival", exact: true }),
    });
    await expect(row).toBeVisible();
    for (const action of ["Start", "Stop", "Restart"])
      await expect(
        row.getByRole("button", { name: `${action} Survival`, exact: true }),
      ).toHaveCount(0);
    if (screen === "servers") {
      const listing = page.locator(".table-container").filter({ has: row });
      await screenshot(page, "servers-view-only.png", listing);
      await page.setViewportSize({ width: 390, height: 844 });
    }
  }
  await page
    .getByRole("button", { name: "Open Survival", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Activity", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Console", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "More server actions", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("menuitem", { name: "Edit server", exact: true }),
  ).toHaveCount(0);
});
