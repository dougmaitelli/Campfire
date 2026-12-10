import { test, expect } from "./fixtures";
import { login, openScreen } from "./screens";
import type { MonitoringSnapshot } from "../web/src/api/monitoring";

test("current player lists render on server lists and clear when empty or stale", async ({
  page,
}) => {
  await login(page);
  let names = ["Alex", "Sam <guest>"];
  let fresh = true;
  await page.route("**/api/v1/monitoring", async (route) => {
    const response = await route.fetch();
    const snapshot = (await response.json()) as MonitoringSnapshot;
    const server = snapshot.servers.find((item) => item.id === "survival");
    if (!server) throw new Error("Missing Survival fixture");
    server.game = {
      updated_at: snapshot.collected_at,
      ...(fresh
        ? {
            state: {
              players: names.length,
              fields: { player_names: names },
              field_labels: { player_names: "Online players" },
            },
          }
        : {}),
    };
    await route.fulfill({ response, json: snapshot });
  });
  await page.reload();
  const readings = page.getByRole("group", { name: "Game data", exact: true });
  await expect(readings).toContainText("Online players");
  const serverRow = page.getByRole("row").filter({
    has: page.getByRole("button", { name: "Open Survival", exact: true }),
  });
  for (const screen of ["dashboard", "servers"]) {
    if (screen === "servers") await openScreen(page, "servers", "Servers");
    await page.setViewportSize({ width: 1400, height: 900 });
    await expect(serverRow.locator("+ tr").locator(readings)).toContainText(
      "Alex, Sam <guest>",
    );
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(serverRow.locator(readings)).toContainText(
      "Alex, Sam <guest>",
    );
  }
  names = [];
  await page.reload();
  await expect(readings).toContainText("None");
  await expect(readings).not.toContainText("Alex");
  names = ["Taylor"];
  await page.reload();
  await expect(readings).toContainText("Taylor");
  fresh = false;
  await page.reload();
  await expect(readings).toHaveCount(0);
  await expect(page.getByText("Taylor", { exact: true })).toHaveCount(0);
});
