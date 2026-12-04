import { test, expect, prepareScreenshot } from "./fixtures";
import { login, openScreen } from "./screens";
import { Capability } from "../web/src/contracts/capabilities";

test("Spark features report negotiated, outdated and missing capabilities separately", async ({
  page,
}) => {
  await login(page);

  const inventory = await (await page.request.get("/api/v1/sparks")).json();
  expect(inventory.length).toBeGreaterThan(0);
  for (const summary of inventory)
    expect(summary).not.toHaveProperty("capabilities");
  const detailResponse = await page.request.get("/api/v1/sparks/mock-europe");
  expect(detailResponse.ok()).toBe(true);
  const detail = await detailResponse.json();
  const ids = detail.capabilities.map((entry: { id: string }) => entry.id);
  expect(new Set(ids).size).toBe(ids.length);
  expect(ids.sort()).toEqual(Object.values(Capability).sort());
  let partial = false;
  await page.route("**/api/v1/sparks/mock-europe", async (route) => {
    const response = await route.fetch();
    const value = await response.json();
    const update = (spark: {
      id: string;
      capabilities: {
        id: string;
        latest_version?: number;
        supported_version?: number;
      }[];
    }) =>
      spark.id === "mock-europe"
        ? {
            ...spark,
            capabilities: spark.capabilities.map(
              ({ id, latest_version, supported_version }) => {
                if (partial && id === Capability.Configure)
                  return {
                    id,
                    state: "outdated",
                    supported_version: 2,
                    latest_version: 3,
                  };
                if (partial && id === Capability.FilePermissions)
                  return { id, state: "unavailable", latest_version: 1 };
                return {
                  id,
                  state: "available",
                  supported_version: latest_version ?? supported_version,
                };
              },
            ),
          }
        : spark;
    await route.fulfill({
      response,
      json: update(value),
    });
  });
  await page.reload();
  await openScreen(page, "sparks", "Sparks");
  const details = page.getByRole("button", {
    name: "View details for Europe",
    exact: true,
  });
  await details.click();
  const dialog = page.getByRole("dialog");
  const features = dialog.getByRole("region", {
    name: "Spark features",
    exact: true,
  });
  await expect(
    features.getByRole("heading", {
      name: `Features (${ids.length}/${ids.length})`,
      exact: true,
    }),
  ).toBeVisible();
  await expect(features.getByRole("listitem")).toHaveCount(ids.length);
  await page.setViewportSize({ width: 390, height: 1800 });
  await prepareScreenshot(page);
  await expect(features).toHaveScreenshot([
    "crops",
    "spark-features-mobile.png",
  ]);
  await dialog
    .getByRole("button", { name: "Close", exact: true })
    .first()
    .click();

  partial = true;
  await page.setViewportSize({ width: 1400, height: 1400 });
  await page.reload();
  await details.click();
  await expect(
    features.getByRole("heading", {
      name: `Features (${ids.length - 2}/${ids.length})`,
      exact: true,
    }),
  ).toBeVisible();
  await expect(features.getByTitle(Capability.Configure)).toContainText(
    "v2 → v3",
  );
  await expect(features.getByTitle(Capability.FilePermissions)).toContainText(
    "Unavailable",
  );
  await features.scrollIntoViewIfNeeded();
  await prepareScreenshot(page);
  await expect(features).toHaveScreenshot([
    "crops",
    "spark-features-partial.png",
  ]);
});

test("Spark drawer follows detail connectivity and clears actions when access is revoked", async ({
  page,
}) => {
  await login(page);
  const response = await page.request.get("/api/v1/sparks/mock-europe");
  const spark = await response.json();
  let state: "online" | "offline" | "denied" = "online";
  await page.route("**/api/v1/sparks", async (route) => {
    const inventory = await route.fetch();
    const summaries = await inventory.json();
    await route.fulfill({
      response: inventory,
      json: summaries.map((summary: { id: string }) =>
        summary.id === spark.id
          ? { ...summary, connected: true, agent_version: "v1.0.0" }
          : summary,
      ),
    });
  });
  await page.route("**/api/v1/sparks/mock-europe", async (route) => {
    if (state === "denied")
      return route.fulfill({
        status: 403,
        json: { error: "Spark access revoked" },
      });
    const connected = state === "online";
    await route.fulfill({
      json: {
        ...spark,
        disabled: false,
        connected,
        agent_version: connected ? "v2.0.0" : undefined,
        capabilities: [
          connected
            ? { id: Capability.Prune, state: "available", supported_version: 1 }
            : { id: Capability.Prune, state: "unknown", latest_version: 1 },
        ],
      },
    });
  });
  await openScreen(page, "sparks", "Sparks");
  await page
    .getByRole("button", { name: "View details for Europe", exact: true })
    .click();
  const drawer = page.getByRole("dialog");
  await expect(drawer.getByTitle("Connected - v2.0.0")).toBeVisible();
  const actions = drawer.getByRole("button", { name: "Actions", exact: true });
  const prune = drawer.getByRole("menuitem", { name: "Prune", exact: true });
  await actions.click();
  await expect(prune).toBeEnabled();
  await page.keyboard.press("Escape");
  state = "offline";
  await expect(drawer.getByText("Disconnected", { exact: true })).toBeVisible({
    timeout: 12000,
  });
  await expect(drawer.getByTitle(Capability.Prune)).toContainText("Unknown");
  await actions.click();
  await expect(prune).toBeDisabled();
  state = "denied";
  await expect(drawer.getByRole("alert")).toContainText(
    "Spark access revoked",
    { timeout: 12000 },
  );
  await expect(actions).toHaveCount(0);
  await expect(drawer.getByTitle(Capability.Prune)).toHaveCount(0);
  await expect(
    drawer.getByRole("button", { name: "Edit Spark" }),
  ).toBeDisabled();
});
