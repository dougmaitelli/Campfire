import { test, expect, screenshot, pageFixture } from "./fixtures";
import { readAuthenticatedSession } from "./auth";
import type { Role } from "../web/src/api/access";
import type { Schedule } from "../web/src/api/activity";
import { login, openScreen } from "./screens";

test("upcoming schedule rows open details while related links and toggles stay independent", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "dashboard", "Overview");
  const table = page.getByRole("table", {
    name: "Upcoming schedules",
    exact: true,
  });
  const row = table.getByRole("row").filter({ hasText: "Nightly restart" });
  await expect(row).toBeVisible();
  await expect(
    row.getByRole("link", { name: "Nightly restart", exact: true }),
  ).toHaveCount(0);
  await expect(page.locator(".dashboard-activity-grid")).toHaveScreenshot([
    "crops",
    "dashboard-activity.png",
  ]);
  await row.getByRole("link", { name: "Survival", exact: true }).click();
  const server = page.getByRole("dialog", { name: "Server", exact: true });
  await expect(server).toBeVisible();
  await expect(
    page.getByRole("dialog", { name: "Nightly restart", exact: true }),
  ).toHaveCount(0);
  await server
    .getByRole("button", { name: "Close", exact: true })
    .last()
    .click();
  await row.getByRole("cell").nth(2).click();
  const schedule = page.getByRole("dialog", {
    name: "Nightly restart",
    exact: true,
  });
  await expect(schedule).toBeVisible();
  await expect(page).toHaveURL(/#dashboard$/);
  await schedule
    .getByRole("button", { name: "Close", exact: true })
    .last()
    .click();
  await row.getByRole("switch").click();
  await expect(row).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("schedules open an overview before editing and saved changes persist", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "schedules", "Schedules");
  await page
    .getByRole("button", {
      name: "View details for Nightly restart",
      exact: true,
    })
    .click();
  const overview = page.getByRole("dialog", {
    name: "Nightly restart",
    exact: true,
  });
  await expect(overview.getByText("0 3 * * *", { exact: true })).toBeVisible();
  await expect(overview.getByText("UTC", { exact: true })).toBeVisible();
  await expect(overview.getByRole("textbox")).toHaveCount(0);
  for (const name of [
    "Enabled",
    "Recurring",
    "Only run when the server is running",
  ]) {
    const toggle = overview.getByRole(
      name === "Enabled" ? "switch" : "checkbox",
      { name, exact: true },
    );
    await expect(toggle).toBeChecked();
    await expect(toggle).toBeDisabled();
  }
  const history = overview.getByRole("region", {
    name: "Execution history",
    exact: true,
  });
  await expect(history.getByRole("row")).toHaveCount(2);
  await expect(history.getByText("Succeeded", { exact: true })).toBeVisible();
  await screenshot(page, "schedule-details.png", overview);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "schedule-details-mobile.png", overview);
  await overview
    .getByRole("button", { name: "Edit schedule", exact: true })
    .click();
  const editor = page.getByRole("dialog", {
    name: "Edit schedule",
    exact: true,
  });
  await editor
    .getByRole("textbox", { name: "Name", exact: true })
    .fill("Evening restart");
  await editor
    .getByRole("button", { name: "Save schedule", exact: true })
    .click();
  await expect(editor).toHaveCount(0);
  await page.reload();
  await page
    .getByRole("button", {
      name: "View details for Evening restart",
      exact: true,
    })
    .click();
  await expect(
    page.getByRole("dialog", { name: "Evening restart", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close", exact: true })
    .last()
    .click();
  await openScreen(page, "dashboard", "Overview");
  await page
    .getByRole("table", { name: "Upcoming schedules", exact: true })
    .getByRole("row")
    .filter({ hasText: "Evening restart" })
    .getByRole("cell")
    .nth(2)
    .click();
  await expect(page).toHaveURL(/#dashboard$/);
  await expect(
    page
      .getByRole("dialog", { name: "Evening restart", exact: true })
      .getByRole("button", { name: "Edit schedule", exact: true }),
  ).toBeVisible();
});

for (const value of [true, false]) {
  test(`backup schedule booleans display read-only controls when ${value}`, async ({
    page,
    baseURL,
  }) => {
    await login(page);
    const session = await page.request.get("/api/v1/auth/session");
    const { csrf_token } = await readAuthenticatedSession(session);
    const response = await page.request.post("/api/v1/schedules", {
      headers: { "X-CSRF-Token": csrf_token, Origin: baseURL! },
      data: {
        server_id: "survival",
        name: "Scheduled backup",
        action: "backup",
        command: "",
        backup_mode: "full",
        backup_stop_server: value,
        cron_expression: value ? "0 3 * * *" : "",
        time_zone: "UTC",
        next_run_at: value ? undefined : 1792765800,
        enabled: value,
        only_when_running: value,
      },
    });
    expect(response.ok()).toBeTruthy();
    const schedule = (await response.json()) as Schedule;
    await page.goto(`/#schedules/${schedule.id}`);
    const overview = page.getByRole("dialog", {
      name: "Scheduled backup",
      exact: true,
    });
    for (const name of [
      "Enabled",
      "Recurring",
      "Only run when the server is running",
      "Stop server during backup",
    ]) {
      const toggle = overview.getByRole(
        name === "Enabled" ? "switch" : "checkbox",
        { name, exact: true },
      );
      await expect(toggle).toBeChecked({ checked: value });
      await expect(toggle).toBeDisabled();
    }
    await expect(overview.getByText("Run at", { exact: true })).toHaveCount(
      value ? 0 : 1,
    );
    if (!value) {
      await screenshot(page, "schedule-backup-details.png", overview);
      await page.setViewportSize({ width: 390, height: 844 });
      await screenshot(page, "schedule-backup-details-mobile.png", overview);
    }
  });
}

for (const permissions of [
  ["server.view"],
  ["server.view", "server.operate"],
  ["server.view", "server.configure"],
]) {
  test(`schedule overview stays read-only with ${permissions.join(", ")}`, async ({
    page,
    request,
    baseURL,
  }) => {
    await login(page, "viewer");
    const admin = await request.post("/api/v1/auth/login", {
      data: { username: "admin", password: "Campfire-E2E-Password1!" },
    });
    expect(admin.ok()).toBeTruthy();
    const { csrf_token } = await readAuthenticatedSession(admin);
    const headers = { "X-CSRF-Token": csrf_token, Origin: baseURL! };
    const roleResponse = await request.post("/api/v1/roles", {
      headers,
      data: {
        name: "Schedule reader",
        scope: "server",
        permissions: [...permissions, "server.schedules.read"],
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
    await expect(
      page.getByRole("switch", {
        name: "Enable schedule Nightly restart",
        exact: true,
      }),
    ).toBeDisabled();
    await page
      .getByRole("button", {
        name: "View details for Nightly restart",
        exact: true,
      })
      .press("Enter");
    const overview = page.getByRole("dialog", {
      name: "Nightly restart",
      exact: true,
    });
    await expect(overview).toBeVisible();
    await expect(
      overview.getByRole("button", { name: "Edit schedule", exact: true }),
    ).toHaveCount(0);
    await expect(overview.getByRole("textbox")).toHaveCount(0);
    await overview.getByRole("link", { name: "Survival", exact: true }).click();
    await expect(page.getByRole("dialog")).toHaveCount(2);
    await page
      .getByRole("dialog")
      .last()
      .getByRole("button", { name: "Close", exact: true })
      .last()
      .click();
    await overview
      .getByRole("button", { name: "Close", exact: true })
      .last()
      .click();
    await openScreen(page, "schedules", "Schedules");
    await expect(
      page.getByRole("switch", {
        name: "Enable schedule Nightly restart",
        exact: true,
      }),
    ).toBeDisabled();
    await page
      .getByRole("button", {
        name: "View details for Nightly restart",
        exact: true,
      })
      .click();
    await expect(overview).toBeVisible();
    await expect(
      overview.getByRole("button", { name: "Edit schedule", exact: true }),
    ).toHaveCount(0);
    await page.goto("/#schedules/nightly-restart");
    await expect(overview).toBeVisible();
    await expect(
      overview.getByRole("button", { name: "Edit schedule", exact: true }),
    ).toHaveCount(0);
    const session = await page.request.get("/api/v1/auth/session");
    const viewer = await readAuthenticatedSession(session);
    expect(
      (
        await page.request.patch("/api/v1/schedules/nightly-restart", {
          headers: { "X-CSRF-Token": viewer.csrf_token },
          data: { enabled: false },
        })
      ).status(),
    ).toBe(403);
  });
}

for (const entry of ["deep link", "inspection drawer"] as const) {
  test(`schedule ${entry} survives a failed first read and opens on recovery`, async ({
    page,
  }) => {
    await login(page);
    await openScreen(page, "dashboard", "Overview");
    const row = page
      .getByRole("table", { name: "Upcoming schedules" })
      .getByRole("row")
      .filter({ hasText: "Nightly restart" });
    await expect(row).toBeVisible();
    let offline = true;
    await page.route("**/api/v1/schedules", (route) =>
      offline ? route.abort("connectionfailed") : route.continue(),
    );

    if (entry === "deep link") await page.goto("/#schedules/nightly-restart");
    else await row.getByRole("cell").nth(2).click();
    await expect(
      page.getByText("Connection to Campfire interrupted. Retrying…"),
    ).toBeVisible();
    if (entry === "deep link")
      await expect(page).toHaveURL(/#schedules\/nightly-restart$/);
    else await expect(page.getByRole("dialog")).toBeVisible();

    offline = false;
    await expect(
      page.getByRole("dialog", { name: "Nightly restart", exact: true }),
    ).toBeVisible({ timeout: 15_000 });
  });
}

test("a schedule without server access cannot be opened through a direct link", async ({
  page,
}) => {
  await login(page, "viewer");
  await page.goto("/#schedules/nightly-restart");
  await expect(page).toHaveURL(/#schedules$/);
  await expect(page.getByRole("dialog")).toHaveCount(0);
});

test("the seeded observer can view schedules but cannot toggle them", async ({
  page,
}) => {
  await login(page, "observer");
  const upcoming = page.getByRole("table", {
    name: "Upcoming schedules",
    exact: true,
  });
  const row = upcoming.getByRole("row").filter({ hasText: "Nightly restart" });
  await expect(
    row.getByRole("switch", {
      name: "Enable schedule Nightly restart",
      exact: true,
    }),
  ).toBeDisabled();
  await row.getByRole("cell").nth(2).click();
  const overview = page.getByRole("dialog", {
    name: "Nightly restart",
    exact: true,
  });
  await expect(
    overview.getByRole("button", { name: "Edit schedule", exact: true }),
  ).toHaveCount(0);
  await expect(
    overview
      .getByRole("region", { name: "Execution history", exact: true })
      .getByRole("row"),
  ).toHaveCount(2);
  await overview
    .getByRole("button", { name: "Close", exact: true })
    .last()
    .click();
  await openScreen(page, "schedules", "Schedules");
  await expect(
    page.getByRole("switch", {
      name: "Enable schedule Nightly restart",
      exact: true,
    }),
  ).toBeDisabled();
  await page
    .getByRole("button", {
      name: "View details for Nightly restart",
      exact: true,
    })
    .click();
  await expect(overview).toBeVisible();
  await expect(
    overview.getByRole("button", { name: "Edit schedule", exact: true }),
  ).toHaveCount(0);
  const session = await page.request.get("/api/v1/auth/session");
  const { csrf_token } = await readAuthenticatedSession(session);
  expect(
    (
      await page.request.patch("/api/v1/schedules/nightly-restart", {
        headers: { "X-CSRF-Token": csrf_token },
        data: { enabled: false },
      })
    ).status(),
  ).toBe(403);
});

test("schedule history navigates numbered pages without appending or including other schedules", async ({
  page,
}) => {
  await login(page);
  const at = Math.floor(new Date("2026-10-22T12:00:00Z").getTime() / 1000);
  const runs = Array.from({ length: 42 }, (_, index) => ({
    id: `attempt-${index}`,
    schedule_id: "nightly-restart",
    retry_of: "",
    recurring: true,
    server_id: "survival",
    server_name: "Survival",
    user_id: 1,
    username: "admin",
    action: "restart",
    state: "succeeded",
    message: `Attempt ${index}`,
    created_at: at - index * 60,
    started_at: at - index * 60,
    finished_at: at - index * 60 + 1,
  }));
  await page.route("**/api/v1/schedules/executions?*", (route) => {
    const query = new URL(route.request().url()).searchParams;
    if (query.get("schedule_id") !== "nightly-restart") return route.continue();
    const number = Number(query.get("page") ?? 1);
    const size = Number(query.get("page_size") ?? 20);
    expect([20, 50, 100]).toContain(size);
    return route.fulfill({
      json: pageFixture(
        runs.slice((number - 1) * size, number * size),
        number,
        runs.length,
        size,
      ),
    });
  });
  await page.goto("/#schedules/nightly-restart?page_size=100");
  const history = page
    .getByRole("dialog")
    .getByRole("region", { name: "Execution history", exact: true });
  const goTo = history.getByRole("spinbutton", {
    name: "Go to page",
    exact: true,
  });
  await expect(history.getByRole("row")).toHaveCount(21);
  await expect(goTo).toHaveValue("1");
  await history.getByRole("button", { name: "Next", exact: true }).click();
  await expect(history.getByText("Attempt 20", { exact: true })).toBeVisible();
  await expect(history.getByText("Attempt 0", { exact: true })).toHaveCount(0);
  await expect(goTo).toHaveValue("2");
  await goTo.fill("3");
  await history.getByRole("button", { name: "Go", exact: true }).click();
  await expect(history.getByRole("row")).toHaveCount(3);
  await expect(goTo).toHaveValue("3");
  await expect(history.getByText("Attempt 41", { exact: true })).toBeVisible();
  await expect(
    history.getByRole("button", { name: "Next", exact: true }),
  ).toBeDisabled();
  await history.getByRole("button", { name: "Page 1", exact: true }).click();
  await expect(history.getByText("Attempt 0", { exact: true })).toBeVisible();
  await expect(goTo).toHaveValue("1");
  await page.goBack();
  await expect(history.getByText("Attempt 41", { exact: true })).toBeVisible();
  await expect(goTo).toHaveValue("3");
  await page.goForward();
  await expect(history.getByText("Attempt 0", { exact: true })).toBeVisible();
  await expect(goTo).toHaveValue("1");
  await history
    .getByRole("combobox", { name: "Rows per page", exact: true })
    .click();
  await page.getByRole("option", { name: "50", exact: true }).click();
  await expect(history.getByRole("row")).toHaveCount(43);
  await expect(page).toHaveURL(
    /#schedules\/nightly-restart\?page_size=100&execution_page_size=50$/,
  );
  await page.goBack();
  await expect(history.getByRole("row")).toHaveCount(21);
  await expect(
    history.getByRole("combobox", { name: "Rows per page", exact: true }),
  ).toHaveText("20");
});

test("schedule history can retry a failed request and display an empty result", async ({
  page,
}) => {
  await login(page);
  let failed = true;
  await page.route("**/api/v1/schedules/executions?*", (route) => {
    if (
      new URL(route.request().url()).searchParams.get("schedule_id") !==
      "nightly-restart"
    )
      return route.continue();
    return failed
      ? route.fulfill({
          status: 408,
          json: { error: "History request timed out." },
        })
      : route.fulfill({ json: pageFixture([]) });
  });
  await page.goto("/#schedules/nightly-restart");
  const overview = page.getByRole("dialog", {
    name: "Nightly restart",
    exact: true,
  });
  const history = overview.getByRole("region", {
    name: "Execution history",
    exact: true,
  });
  await expect(history.getByRole("alert")).toContainText(
    "History request timed out.",
  );
  failed = false;
  await history.getByRole("button", { name: "Try again", exact: true }).click();
  await expect(
    history.getByText("No executions recorded", { exact: true }),
  ).toBeVisible();
  await expect(
    overview.getByRole("button", { name: "Edit schedule", exact: true }),
  ).toBeEnabled();
});
