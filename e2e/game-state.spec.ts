import { RuntimeState } from "../web/src/contracts/domains";
import { test, expect, prepareScreenshot } from "./fixtures";
import { login, openScreen } from "./screens";
import type { MonitoringSnapshot } from "../web/src/api/monitoring";

test("game state shows optional fields and hides stale values", async ({
  page,
}) => {
  await login(page);
  const collectedAt = await page.evaluate(() => Math.floor(Date.now() / 1000));
  let mode: "full" | "unlabeled" | "players" | "stale" | "expired" | "stopped" =
    "full";
  await page.route("**/api/v1/monitoring", async (route) => {
    const response = await route.fetch();
    const snapshot = (await response.json()) as MonitoringSnapshot;
    snapshot.collected_at = collectedAt;
    const server = snapshot.servers.find((item) => item.id === "survival");
    if (!server) throw new Error("Missing survival fixture");
    if (mode === "stopped") server.usage.state = RuntimeState.Stopped;
    server.game = {
      updated_at: snapshot.collected_at - (mode === "expired" ? 60 : 0),
      ...(mode === "stale"
        ? {}
        : {
            state:
              mode === "players"
                ? { players: 0 }
                : {
                    players: 3,
                    capacity: 20,
                    fields: { map: "Integration world", game_mode: "Survival" },
                    ...(mode === "unlabeled"
                      ? {}
                      : {
                          field_labels: { map: "Map", game_mode: "Game mode" },
                        }),
                  },
          }),
    };
    await route.fulfill({ response, json: snapshot });
  });
  await page.reload();
  const readings = page.getByRole("group", { name: "Game data", exact: true });
  await expect(readings).toContainText("3 / 20");
  await expect(readings).toContainText("Integration world");
  await expect(readings).toContainText("Game mode");
  await expect(readings).not.toContainText("Last updated");
  await readings.hover();
  await expect(readings).toHaveAttribute("title", /^Last updated /);
  const serverRow = page.getByRole("row").filter({
    has: page.getByRole("button", { name: "Open Survival", exact: true }),
  });
  for (const [width, size] of [
    [1400, "desktop"],
    [1150, "narrow"],
  ] as const) {
    await page.setViewportSize({ width, height: 1000 });
    await prepareScreenshot(page);
    await expect(
      page.getByRole("table", {
        name: "Measured server resources",
        exact: true,
      }),
    ).toHaveScreenshot(["crops", `overview-game-state-table-${size}.png`]);
  }
  await page.setViewportSize({ width: 1000, height: 1000 });
  await prepareScreenshot(page);
  await expect(serverRow).toHaveScreenshot([
    "crops",
    "overview-game-state-row.png",
  ]);
  await page.setViewportSize({ width: 390, height: 844 });
  await prepareScreenshot(page);
  await serverRow.hover();
  await expect(serverRow).toHaveScreenshot([
    "crops",
    "overview-game-state-row-mobile.png",
  ]);
  await openScreen(page, "servers", "Servers");
  for (const [width, size] of [
    [1400, "desktop"],
    [1150, "narrow"],
  ] as const) {
    await page.setViewportSize({ width, height: 1000 });
    await prepareScreenshot(page);
    await page
      .getByRole("row")
      .filter({ has: readings })
      .filter({ visible: true })
      .hover();
    await expect(
      page.getByRole("table", { name: "Game servers", exact: true }),
    ).toHaveScreenshot(["crops", `servers-game-state-table-${size}.png`]);
  }
  await readings.click();
  await expect(page).toHaveURL(/#servers\/survival\/console$/);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await openScreen(page, "servers", "Servers");
  await page.setViewportSize({ width: 1000, height: 1000 });
  await prepareScreenshot(page);
  await expect(
    page.getByRole("row").filter({
      has: page.getByRole("button", {
        name: "Open Survival",
        exact: true,
      }),
    }),
  ).toHaveScreenshot(["crops", "servers-game-state-row.png"]);
  await openScreen(page, "dashboard", "Overview");
  await page.setViewportSize({ width: 1400, height: 1000 });
  await readings.click();
  await expect(page).toHaveURL(/#servers\/survival\/console$/);
  await openScreen(page, "dashboard", "Overview");
  mode = "unlabeled";
  await page.reload();
  await expect(readings.locator("dt")).toHaveText([
    "Players",
    "map",
    "game_mode",
  ]);
  mode = "players";
  await page.reload();
  await expect(readings).toContainText("Players0");
  await expect(readings).not.toContainText("Map");
  await expect(readings).not.toContainText("Integration world");
  for (const unavailable of ["stale", "expired", "stopped"] as const) {
    mode = unavailable;
    await page.reload();
    await expect(readings).toContainText("Game data unavailable");
    await expect(readings).not.toContainText("Players");
    await expect(readings).not.toContainText("Integration world");
  }
  await readings.focus();
  await expect(readings).toBeFocused();
  await expect(readings).toHaveAccessibleDescription(/^Last updated /);
});

test("secondary readings are available only in console details", async ({
  page,
}) => {
  await login(page);
  await page.route("**/api/v1/monitoring", async (route) => {
    const response = await route.fetch();
    const snapshot = (await response.json()) as MonitoringSnapshot;
    const server = snapshot.servers.find((item) => item.id === "survival")!;
    snapshot.sparks!.find(
      (spark) => spark.id === server.spark_id,
    )!.agent_update_available = true;
    server.game = {
      updated_at: snapshot.collected_at,
      secondary_fields: ["field.world"],
      state: { players: 3, capacity: 20, fields: { world: "Secondary world" } },
    };
    await route.fulfill({ response, json: snapshot });
  });
  await page.reload();
  const readings = page.getByRole("group", { name: "Game data", exact: true });
  for (const surface of ["dashboard", "servers"]) {
    if (surface === "servers") await openScreen(page, "servers", "Servers");
    await expect(readings).toContainText("3 / 20");
    await expect(readings).not.toContainText("Secondary world");
    await expect(readings.getByRole("button")).toHaveCount(0);
  }
  await readings.click();
  await expect(page).toHaveURL(/#servers\/survival\/console$/);
  const warning = page.getByText(
    /This server’s Spark node is not running the latest version/,
  );
  await expect(warning).toBeVisible();
  const show = readings.getByRole("button", { name: "Show details" });
  await show.click();
  await expect(readings).toContainText("Secondary world");
  const detailsBox = (await readings.boundingBox())!;
  expect(detailsBox.y + detailsBox.height).toBeLessThanOrEqual(
    (await warning.boundingBox())!.y,
  );
  await readings.getByRole("button", { name: "Hide details" }).click();
  await expect(readings).not.toContainText("Secondary world");
  await show.click();
  await page.reload();
  await expect(show).toBeVisible();
  await expect(readings).not.toContainText("Secondary world");
});

test("secondary-only snapshots leave no empty game row or cell on desktop or mobile", async ({
  page,
}) => {
  await login(page);
  await page.route("**/api/v1/monitoring", async (route) => {
    const response = await route.fetch();
    const snapshot = (await response.json()) as MonitoringSnapshot;
    snapshot.servers.find((item) => item.id === "survival")!.game = {
      updated_at: snapshot.collected_at,
      secondary_fields: ["field.world", "field.tick_rate"],
      state: { fields: { world: "Secondary world", tick_rate: 20 } },
    };
    await route.fulfill({ response, json: snapshot });
  });
  await Promise.all([
    page.waitForResponse("**/api/v1/monitoring"),
    page.reload(),
  ]);
  const open = page.getByRole("button", { name: "Open Survival", exact: true });
  const row = page.getByRole("row").filter({ has: open });
  for (const surface of ["dashboard", "servers"]) {
    if (surface === "servers") await openScreen(page, "servers", "Servers");
    for (const width of [1400, 390]) {
      await page.setViewportSize({ width, height: 900 });
      await expect(open).toBeVisible();
      await expect(row.locator("td.game-state-inline-cell")).toBeHidden();
      await expect(row.locator("+ tr.server-game-state-row")).toBeHidden();
      await expect(
        page.getByText("Secondary world", { exact: true }),
      ).toHaveCount(0);
    }
  }
  await open.click();
  const readings = page.getByRole("group", { name: "Game data", exact: true });
  await expect(readings.locator("dd")).toHaveCount(0);
  await readings.getByRole("button", { name: "Show details" }).click();
  await expect(readings.locator("dd")).toHaveText(["Secondary world", "20"]);
});

test("field labels and raw keys retain their supplied casing", async ({
  page,
}) => {
  await login(page);
  const labels = ["World name", "Server.status", "Server URL", "Invite code"];
  await page.route("**/api/v1/monitoring", async (route) => {
    const response = await route.fetch();
    const snapshot = (await response.json()) as MonitoringSnapshot;
    const server = snapshot.servers.find((item) => item.id === "survival")!;
    server.game = {
      updated_at: snapshot.collected_at,
      state: {
        fields: {
          ...Object.fromEntries(labels.map((_, i) => [`label${i}`, "value"])),
          raw_key: "value",
        },
        field_labels: Object.fromEntries(
          labels.map((label, i) => [`label${i}`, label]),
        ),
      },
    };
    await route.fulfill({ response, json: snapshot });
  });
  await page.reload();
  const readings = page.getByRole("group", { name: "Game data", exact: true });
  await expect(readings.locator("dt")).toHaveText([...labels, "raw_key"]);
  expect(
    await readings
      .locator("dt")
      .evaluateAll((elements) =>
        elements.map((element) => (element as HTMLElement).innerText),
      ),
  ).toEqual([...labels, "raw_key"]);
});
