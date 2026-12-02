import { readFile } from "node:fs/promises";
import { test, expect, screenshot } from "./fixtures";
import type { Ember } from "../web/src/contracts/ember";
import type { Server } from "../web/src/api/servers";
import { login, openScreen, openServerEditor } from "./screens";

test("Egg preview allows opting out of the image launcher before import", async ({
  page,
}) => {
  await login(page);
  await openScreen(page, "embers", "Embers");
  await page
    .getByRole("button", { name: "+ Import Ember", exact: true })
    .click();
  const drawer = page.getByRole("dialog", {
    name: "Import Ember",
    exact: true,
  });
  const source = await readFile(
    new URL(
      "../backend/internal/campfire/service/testdata/eggs/valheim-bepinex.yaml",
      import.meta.url,
    ),
    "utf8",
  );
  await drawer.getByLabel("Definition", { exact: true }).fill(source);
  await expect(
    drawer.getByText("Definition is valid", { exact: true }),
  ).toBeVisible();
  await drawer.getByRole("tab", { name: "Visual editor" }).click();
  for (const step of ["Installation", "Runtime"])
    await drawer
      .getByRole("button", { name: `Next: ${step}`, exact: true })
      .click();
  const mode = drawer.getByLabel("Startup mode", { exact: true });
  await expect(mode).toHaveText("Use image launcher");
  await expect(drawer.getByLabel("Startup shell", { exact: true })).toHaveCount(
    0,
  );
  const [modeBox, userBox, directoryBox] = await Promise.all([
    mode.boundingBox(),
    drawer.getByLabel("Server user", { exact: true }).boundingBox(),
    drawer.getByLabel("Working directory", { exact: true }).boundingBox(),
  ]);
  if (!modeBox || !userBox || !directoryBox)
    throw new Error("Missing runtime controls");
  expect(userBox.y).toBeCloseTo(directoryBox.y, 0);
  expect(directoryBox.x).toBeGreaterThan(userBox.x + userBox.width);
  expect(modeBox.x).toBeCloseTo(userBox.x, 0);
  expect(modeBox.x + modeBox.width).toBeCloseTo(
    directoryBox.x + directoryBox.width,
    0,
  );
  await mode.click();
  await page
    .getByRole("option", { name: "Run startup command directly" })
    .click();
  await expect(drawer.getByLabel("Startup shell", { exact: true })).toHaveText(
    "bash",
  );
  await drawer.getByRole("tab", { name: "JSON / YAML" }).click();
  expect(
    JSON.parse(
      await drawer.getByLabel("Definition", { exact: true }).inputValue(),
    ),
  ).toMatchObject({ startup_mode: "direct" });
});

test("Pelican Valheim BepInEx YAML previews and imports without losing URL constraints or game backup variables", async ({
  page,
}) => {
  const definition = await readFile(
    new URL(
      "../backend/internal/campfire/service/testdata/eggs/valheim-bepinex.yaml",
      import.meta.url,
    ),
    "utf8",
  );
  await login(page);
  await openScreen(page, "embers", "Embers");
  await page
    .getByRole("button", { name: "+ Import Ember", exact: true })
    .click();
  const drawer = page.getByRole("dialog", {
    name: "Import Ember",
    exact: true,
  });
  await screenshot(page, "ember-import-sources.png", drawer);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "ember-import-sources-mobile.png", drawer);
  await page.setViewportSize({ width: 1400, height: 900 });
  await drawer
    .getByRole("textbox", { name: "Definition", exact: true })
    .fill(definition);
  const preview = drawer.getByRole("region", {
    name: "Compatibility preview",
    exact: true,
  });
  await expect(preview.getByRole("heading")).toHaveText("Definition is valid");
  await expect(drawer.getByRole("alert")).toHaveCount(0);
  const importButton = drawer.getByRole("button", {
    name: "Import Ember",
    exact: true,
  });
  await expect(importButton).toBeDisabled();
  await drawer
    .getByRole("checkbox", {
      name: "I understand these setup requirements.",
      exact: true,
    })
    .check();
  await expect(importButton).toBeEnabled();
  await screenshot(page, "pelican-valheim-import.png", drawer);
  await importButton.click();
  await expect(drawer).toHaveCount(0);
  const response = await page.request.get("/api/v1/embers");
  const embers = (await response.json()) as Ember[];
  const imported = embers.find(
    (ember) => ember.name === "Valheim BepInEx fixture",
  );
  if (!imported?.variables || !imported.startup_commands) {
    throw new Error("Imported Ember is missing variables or startup commands");
  }
  expect(
    imported?.variables.find((variable) => variable.name === "BEPINEX_URL"),
  ).toMatchObject({ hidden: true, validation: { format: "url" } });
  expect(
    imported?.variables.find((variable) => variable.name === "BACKUP_COUNT")
      ?.default,
  ).toBe("4");
  expect(imported.startup_mode).toBe("image");
  expect(imported?.startup_commands.Default).toContain(
    "-backups {{BACKUP_COUNT}}",
  );
  await openScreen(page, "servers", "Servers");
  await page
    .getByRole("button", { name: "+ Create server", exact: true })
    .click();
  const create = page.getByRole("dialog", {
    name: "Create server",
    exact: true,
  });
  await create.getByRole("combobox", { name: "Ember", exact: true }).click();
  await page
    .getByRole("option", { name: /^Valheim BepInEx fixture ·/ })
    .click();
  await expect(
    create.getByLabel("ENABLE_CROSSPLAY", { exact: true }),
  ).toHaveCount(0);
  await create
    .getByRole("button", { name: "Next: Variables", exact: true })
    .click();
  await expect(
    create.getByRole("heading", { name: "Variables", exact: true }),
  ).toBeVisible();
  const crossplay = create.getByRole("switch", {
    name: "ENABLE_CROSSPLAY",
    exact: true,
  });
  await expect(crossplay).not.toBeChecked();
  await expect(
    create.getByRole("switch", { name: "AUTO_UPDATE", exact: true }),
  ).toBeChecked();
  await expect(
    create.getByRole("textbox", { name: "ENABLE_CROSSPLAY", exact: true }),
  ).toHaveCount(0);
  await expect(
    create.getByRole("textbox", { name: "BACKUP_COUNT", exact: true }),
  ).toHaveValue("4");
  await expect(
    create.getByRole("textbox", { name: "SRCDS_APPID", exact: true }),
  ).toHaveAttribute("readonly", "");
  await expect(create.getByLabel("BEPINEX_URL", { exact: true })).toHaveCount(
    0,
  );
  await crossplay.check();
  await create
    .getByRole("switch", { name: "PUBLIC_SERVER", exact: true })
    .uncheck();
  const name = create.getByRole("textbox", {
    name: "SERVER_NAME",
    exact: true,
  });
  const next = create.getByRole("button", {
    name: "Next: Resources & ports",
    exact: true,
  });
  await name.fill("");
  await expect(next).toBeDisabled();
  await name.fill("My Server");
  await expect(next).toBeEnabled();
  await create.getByRole("button", { name: "Back", exact: true }).click();
  await expect(
    create.getByRole("heading", { name: "General", exact: true }),
  ).toBeVisible();
  await create
    .getByRole("button", { name: "Next: Variables", exact: true })
    .click();
  await expect(crossplay).toBeChecked();
  await expect(
    create.getByRole("switch", { name: "PUBLIC_SERVER", exact: true }),
  ).not.toBeChecked();
  await screenshot(page, "server-variables.png", create);
  await page.setViewportSize({ width: 390, height: 844 });
  await screenshot(page, "server-variables-mobile.png", create);
  await page.setViewportSize({ width: 320, height: 844 });
  for (const label of [
    "Next: Resources & ports",
    "Next: Backups",
    "Next: Access",
    "Next: Review",
  ]) {
    await create.getByRole("button", { name: label, exact: true }).click();
  }
  await expect(
    create.getByRole("switch", { name: "ENABLE_CROSSPLAY", exact: true }),
  ).toBeChecked();
  await expect(
    create.getByRole("switch", { name: "PUBLIC_SERVER", exact: true }),
  ).not.toBeChecked();
  await expect(
    create.getByRole("switch", { name: "ENABLE_CROSSPLAY", exact: true }),
  ).toBeDisabled();
  await create
    .getByRole("button", { name: "Create server", exact: true })
    .click();
  await expect(create).toHaveCount(0);
  const serversResponse = await page.request.get("/api/v1/servers");
  const servers = (await serversResponse.json()) as Server[];
  const server = servers.find((entry) => entry.ember_id === imported!.id);
  expect(server?.variables.ENABLE_CROSSPLAY).toBe("1");
  expect(server?.variables.PUBLIC_SERVER).toBe("0");
  const edit = await openServerEditor(page, server!.name);
  await edit.getByRole("button", { name: "Variables", exact: true }).click();
  await expect(
    page.getByRole("dialog").getByRole("switch", {
      name: "ENABLE_CROSSPLAY",
      exact: true,
    }),
  ).toBeChecked();
  const savedCrossplay = edit.getByRole("switch", {
    name: "ENABLE_CROSSPLAY",
    exact: true,
  });
  await expect(savedCrossplay).toBeChecked();
  await savedCrossplay.uncheck();
  for (const label of [
    "Next: Resources & ports",
    "Next: Backups",
    "Next: Integrations",
    "Next: Access",
    "Next: Review",
  ]) {
    await edit.getByRole("button", { name: label, exact: true }).click();
  }
  await edit.getByRole("button", { name: "Save changes", exact: true }).click();
  await expect(edit).toHaveCount(0);
  const saved = await page.request.get(`/api/v1/servers/${server!.id}`);
  expect(((await saved.json()) as Server).variables.ENABLE_CROSSPLAY).toBe("0");
});
