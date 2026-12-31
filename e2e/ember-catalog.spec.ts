import { test, expect, screenshot } from "./fixtures";
import { login, openScreen } from "./screens";
import { completeEmber } from "../web/tests/fixtures/ember";

test("catalog list scrolls independently of search and confirmation on mobile", async ({
  page,
}) => {
  await page.route("**/api/v1/embers/catalog", (route) =>
    route.fulfill({
      json: {
        commit: "c".repeat(40),
        entries: Array.from({ length: 24 }, (_, i) => ({
          slug: `game-${i + 1}`,
          preview_url: `https://example.invalid/pinned/${i}`,
          update_url: `https://example.invalid/main/${i}`,
        })),
      },
    }),
  );
  await login(page);
  await openScreen(page, "embers", "Embers");
  await page.getByRole("button", { name: "Browse official catalog" }).click();
  await page.setViewportSize({ width: 390, height: 640 });
  const dialog = page.getByRole("dialog");
  const last = dialog.getByRole("radio", { name: "Game 24", exact: true });
  await last.check();
  await expect(last).toBeChecked();
  await expect(dialog.getByRole("searchbox")).toBeInViewport();
  await expect(
    dialog.getByRole("button", { name: "Review definition" }),
  ).toBeInViewport();
  await expect(
    dialog.getByRole("radio", { name: "Game 1", exact: true }),
  ).not.toBeInViewport();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).not.toBeVisible();
});

test("official catalog previews a pinned file and imports only on confirmation", async ({
  page,
}) => {
  const commit = "c".repeat(40);
  const base =
    "https://raw.githubusercontent.com/dougmaitelli/campfire-embers/";
  const path = "/embers/catalog-game/ember.json";
  const updateURL = base + "main" + path;
  const previewURL = base + commit + path;
  const ember = {
    ...completeEmber(),
    name: "Catalog game",
    art_url: "",
    update_url: previewURL,
  };
  const definition = JSON.stringify(ember);
  let previews = 0;
  await page.route("**/api/v1/embers/catalog", (route) =>
    route.fulfill({
      json: {
        commit,
        entries: [
          {
            slug: "catalog-game",
            art_url: "/game-art/mock-block.svg",
            preview_url: previewURL,
            update_url: updateURL,
          },
        ],
      },
    }),
  );
  await page.route("**/api/v1/embers/preview-url", async (route) => {
    expect(route.request().postDataJSON()).toEqual({ url: previewURL });
    previews++;
    await route.fulfill({
      json: { format: "ember", ember, definition, errors: [], warnings: [] },
    });
  });
  await login(page);
  await openScreen(page, "embers", "Embers");
  const browse = page.getByRole("button", { name: "Browse official catalog" });
  await browse.click();
  const search = page.getByRole("searchbox", { name: "Search games" });
  const confirm = page.getByRole("button", { name: "Review definition" });
  await expect(confirm).toBeDisabled();
  const option = page.getByRole("radio", { name: "Catalog Game", exact: true });
  await expect(page.getByRole("dialog").locator("img")).toBeVisible();
  const row = page.getByRole("row").filter({ has: option });
  await row
    .getByRole("cell", { name: "Catalog Game", exact: true })
    .last()
    .click();
  await expect(option).toBeChecked();
  await expect(confirm).toBeEnabled();
  await search.fill("missing");
  await expect(page.getByText("No matching definitions.")).toBeVisible();
  await search.fill("catalog game");
  expect(previews).toBe(0);
  await expect(confirm).toBeDisabled();
  await option.check();
  await confirm.click();
  const drawer = page.getByRole("dialog", {
    name: "Import Ember",
    exact: true,
  });
  await expect(drawer.getByLabel("Definition", { exact: true })).toHaveValue(
    definition,
  );
  const saved = page.waitForResponse(
    (r) =>
      r.url().endsWith("/api/v1/embers") && r.request().method() === "POST",
  );
  await drawer
    .getByRole("button", { name: "Import Ember", exact: true })
    .click();
  const response = await saved;
  expect(response.status()).toBe(201);
  expect(response.request().postDataJSON()).toMatchObject({
    source_url: updateURL,
    definition,
  });
  expect(previews).toBe(1);
  await browse.click();
  await expect(
    page.getByText("All catalog definitions have been imported."),
  ).toBeVisible();
  await expect(option).toHaveCount(0);
  await expect(confirm).toBeDisabled();
});

test("deleting the last available update removes the Ember actions column", async ({
  page,
}) => {
  const inventory = ["Pending", "Current", "Failed", "Unchecked"].map(
    (name) => ({
      ...completeEmber(),
      id: name.toLowerCase(),
      name,
      art_url: "",
    }),
  );
  await page.route("**/api/v1/embers", (route) =>
    route.fulfill({ json: inventory }),
  );
  await page.route("**/api/v1/embers/updates", (route) =>
    route.fulfill({
      json: [
        { ember_id: "pending", available: true, checked_at: 1 },
        { ember_id: "current", available: false, checked_at: 1 },
        {
          ember_id: "failed",
          available: false,
          checked_at: 1,
          error: "Publisher unavailable.",
        },
      ],
    }),
  );
  await page.route("**/api/v1/embers/pending", (route) => {
    expect(route.request().method()).toBe("DELETE");
    inventory.shift();
    return route.fulfill({ status: 204 });
  });
  await login(page);
  await page.getByRole("link", { name: "Embers", exact: true }).click();
  const table = page.getByRole("table", { name: "Imported Embers" });
  const actions = table.getByRole("columnheader", { name: "Actions" });
  await expect(actions).toHaveCount(1);
  await expect(table.getByText("Up to date")).toBeVisible();
  await expect(table.getByText("Never checked")).toBeVisible();
  await expect(table.getByText("Check failed")).toBeVisible();
  await expect(table.getByText("Publisher unavailable.")).toBeVisible();
  await table.getByRole("button", { name: "Edit Ember Pending" }).click();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await page
    .getByRole("dialog", { name: "Delete Ember?" })
    .getByRole("button", { name: "Delete", exact: true })
    .click();
  await expect(table.getByText("Pending", { exact: true })).toHaveCount(0);
  await expect(table.getByText("Current", { exact: true })).toBeVisible();
  await expect(actions).toHaveCount(0);
  await expect(table.getByRole("button", { name: "Update" })).toHaveCount(0);
});

test("reviewing an Ember update shows the installed definition and confirms the named Ember before deletion", async ({
  page,
}) => {
  const ember = {
    ...completeEmber(),
    name: "E".repeat(96),
    art_url: "",
    startup: "echo " + "x".repeat(400),
  };
  await page.route("**/api/v1/embers", (route) =>
    route.fulfill({ json: [ember] }),
  );
  await page.route("**/api/v1/embers/updates", (route) =>
    route.fulfill({
      json: [{ ember_id: ember.id, available: true, checked_at: 1 }],
    }),
  );
  await page.route(`**/api/v1/embers/${ember.id}/download-update`, (route) =>
    route.fulfill({
      json: {
        format: "ember",
        ember,
        definition: JSON.stringify(ember),
        errors: [],
        warnings: [],
      },
    }),
  );
  await login(page);
  await page.getByRole("link", { name: "Embers", exact: true }).click();
  const table = page.getByRole("table", { name: "Imported Embers" });
  const update = table.getByRole("button", { name: "Update", exact: true });
  await expect(
    table.getByRole("cell", { name: "Update available", exact: true }),
  ).toBeVisible();
  await expect(table.getByRole("columnheader").last()).toHaveAccessibleName(
    "Actions",
  );
  await screenshot(page, "ember-update-row.png", table);
  await page.setViewportSize({ width: 375, height: 700 });
  await expect(update).toBeInViewport({ ratio: 1 });
  await screenshot(page, "ember-update-row-mobile.png", table);
  await update.click();
  const drawer = page.getByRole("dialog", { name: "Review Ember update" });
  await drawer.getByText("Compare with the installed definition").click();
  const installed = drawer.locator("details[open] pre");
  await expect(installed).toContainText(ember.startup);
  await drawer.getByRole("button", { name: "Delete", exact: true }).click();
  const confirm = page.getByRole("dialog", { name: "Delete Ember?" });
  await expect(confirm).toContainText(ember.name);
  await confirm.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(confirm).toBeHidden();
  await expect(drawer).toBeVisible();
});
