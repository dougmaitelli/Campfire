const gameAddress = "play.lanterngrove.example:25565";
export const serverName = "Lantern Grove";

function button(scope, name) {
  return scope.getByRole("button", { name, exact: true });
}

export async function importEmber({ page, click, type, hold, expect }) {
  const [listed] = await Promise.all([
    page.waitForResponse((r) => r.url().endsWith("/api/v1/embers/catalog"), {
      timeout: 15_000,
    }),
    click(button(page, "Browse official catalog")),
  ]);
  if (!listed.ok())
    throw new Error(`Catalog listing failed: ${await listed.text()}`);
  const catalog = await listed.json();
  expect(catalog.commit).toMatch(/^[0-9a-f]{40}$/);
  const entry = catalog.entries.find(({ slug }) => slug === "minecraft-paper");
  expect(
    entry,
    "Minecraft Paper must exist in the official catalog",
  ).toBeDefined();
  const picker = page.getByRole("dialog", { name: "Browse official catalog" });
  await hold(750);
  await type(
    picker.getByRole("searchbox", { name: "Search games" }),
    "Minecraft",
  );
  await click(
    picker.getByRole("radio", { name: "Minecraft Paper", exact: true }),
  );
  await hold(550);
  const [reviewed] = await Promise.all([
    page.waitForResponse(
      (r) => r.url().endsWith("/api/v1/embers/preview-url"),
      {
        timeout: 15_000,
      },
    ),
    click(button(picker, "Review definition")),
  ]);
  if (!reviewed.ok())
    throw new Error(`Catalog preview failed: ${await reviewed.text()}`);
  expect(reviewed.request().postDataJSON().url).toBe(entry.preview_url);
  const drawer = page.getByRole("dialog", {
    name: "Import Ember",
    exact: true,
  });
  const valid = drawer.getByRole("heading", {
    name: "Definition is valid",
    exact: true,
  });
  await expect(valid).toBeVisible();
  await hold(950);
  await valid.scrollIntoViewIfNeeded();
  await hold(850);
  const acknowledgment = drawer.getByRole("checkbox", {
    name: "I understand these setup requirements.",
    exact: true,
  });
  if (await acknowledgment.isVisible()) await click(acknowledgment);
  const [saved] = await Promise.all([
    page.waitForResponse(
      (r) =>
        r.url().endsWith("/api/v1/embers") && r.request().method() === "POST",
    ),
    click(button(drawer, "Import Ember")),
  ]);
  if (!saved.ok())
    throw new Error(`Catalog import failed: ${await saved.text()}`);
  expect(saved.request().postDataJSON().source_url).toBe(entry.update_url);
  const ember = await saved.json();
  await expect(drawer).toHaveCount(0);
  await expect(button(page, `Edit Ember ${ember.name}`)).toBeVisible();
  await hold(1250);
  return {
    ember,
    catalog: {
      commit: catalog.commit,
      slug: entry.slug,
      definition_url: entry.preview_url,
    },
  };
}

export async function createServer({ page, click, type, hold, expect }, ember) {
  const inventory = page.getByRole("table", {
    name: "Game servers",
    exact: true,
  });
  const servers = inventory.getByRole("button", { name: /^Open / });
  const listURL = new URL("/api/v1/servers", page.url()).href;
  const list = async () => {
    const response = await page.request.get(listURL);
    await expect(response).toBeOK();
    return response.json();
  };
  expect(await list()).toEqual([]);
  await expect(page.getByText("No servers yet", { exact: true })).toBeVisible();
  await expect(servers).toHaveCount(0);
  await hold(1000);
  await click(button(page, "+ Create server"));
  const drawer = page.getByRole("dialog", {
    name: "Create server",
    exact: true,
  });
  await click(drawer.getByRole("combobox", { name: "Ember", exact: true }));
  await click(
    page.getByRole("option", {
      name: `${ember.name} · ${ember.id.slice(-6)}`,
      exact: true,
    }),
  );
  await type(
    drawer.getByRole("textbox", { name: "Server name", exact: true }),
    serverName,
  );
  await type(
    drawer.getByLabel("Public game address", { exact: true }),
    gameAddress,
  );
  await expect(drawer.getByText(gameAddress, { exact: true })).toBeVisible();
  const integration = drawer.getByRole("switch", {
    name: "Enable game integration",
    exact: true,
  });
  await click(integration);
  await expect(integration).toBeChecked();
  await click(drawer.getByRole("combobox", { name: "Spark", exact: true }));
  await click(page.getByRole("option", { name: "Europe", exact: true }));
  await click(button(drawer, "Next: Variables"));
  await type(
    drawer.getByRole("textbox", { name: "ACCEPT_EULA", exact: true }),
    "true",
  );
  await hold(550);
  await click(button(drawer, "Next: Resources & ports"));
  await click(drawer.getByRole("combobox", { name: "Host port", exact: true }));
  await click(
    page.getByRole("option", { name: "0.0.0.0 · 25565 / TCP", exact: true }),
  );
  for (const step of ["Backups", "Access", "Review"]) {
    await click(button(drawer, `Next: ${step}`));
  }
  await hold(750);
  const [created] = await Promise.all([
    page.waitForResponse(
      (response) =>
        response.url() === listURL && response.request().method() === "POST",
    ),
    click(button(drawer, "Create server")),
  ]);
  expect(created.ok(), await created.text()).toBe(true);
  const server = await created.json();
  expect(server).toMatchObject({
    id: expect.stringMatching(/\S/),
    name: serverName,
    ember_id: ember.id,
    game_address: gameAddress,
    game_integration: true,
    ports: [{ host_port: 25565, container_port: 25565, protocol: "tcp" }],
  });
  expect(await list()).toMatchObject([{ id: server.id, name: serverName }]);
  await expect(drawer).toHaveCount(0);
  const row = page
    .getByRole("row")
    .filter({ has: page.getByText(serverName, { exact: true }) });
  await expect(
    row.getByRole("link", { name: ember.name, exact: true }),
  ).toBeVisible();
  await expect(servers).toHaveText([serverName]);
  await row.getByText(serverName, { exact: true }).hover();
  await hold(2000);
  return server.id;
}

export async function installServer({ page, click, hold, expect }) {
  await expect(
    page.getByRole("heading", { name: serverName, level: 1, exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Ready to install", exact: true }),
  ).toBeVisible();
  await hold(1100);
  await click(button(page, "Install"));
  const state = page.locator(".server-state");
  await expect(state).toHaveAttribute("data-state", "installing");
  const output = page.getByRole("region", {
    name: "Console output",
    exact: true,
  });
  const lines = output.locator(".xterm-rows");
  await expect(output).toBeVisible();
  await expect(lines).toContainText("Downloading Paper server JAR");
  await expect(lines).toContainText("Installation complete", {
    timeout: 15000,
  });
  await expect(state).toHaveAttribute("data-state", "stopped", {
    timeout: 15000,
  });
  await hold(1100);
  await click(button(page, "Start"));
  await expect(state).toHaveAttribute("data-state", "running", {
    timeout: 15000,
  });
  await expect(
    page.getByRole("combobox", { name: "Command", exact: true }),
  ).toBeEnabled();
  await hold(1100);
}
