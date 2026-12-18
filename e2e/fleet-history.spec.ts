import { test, expect } from "./fixtures";
import { login, openProfileAction, openScreen } from "./screens";

test("account can read and refresh its own retained actions", async ({
  page,
}) => {
  await login(page);
  await page
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  await openProfileAction(page, "My action history");
  const drawer = page.getByRole("dialog", {
    name: "My action history",
    exact: true,
  });
  await expect(
    drawer.getByText(
      /Audit records have no configured age limit|Audit retention:/,
    ),
  ).toBeVisible();
  const reply = page.waitForResponse((r) =>
    r.url().endsWith("/auth/profile/history"),
  );
  await drawer.getByRole("button", { name: "Refresh" }).click();
  expect((await reply).ok()).toBeTruthy();
});

test("Spark diagnostics streams logs and refreshes host readings only on its tab", async ({
  page,
}) => {
  await page.clock.install();
  await login(page);
  await page.route("**/api/v1/sparks/mock-europe", async (route) => {
    const response = await route.fetch();
    const spark = await response.json();
    await route.fulfill({
      response,
      json: {
        ...spark,
        connected: true,
        disabled: false,
        capabilities: spark.capabilities.map((entry: { id: string }) =>
          ["spark.diagnostics.v1", "server.console.stream.v1"].includes(
            entry.id,
          )
            ? { id: entry.id, state: "available", supported_version: 1 }
            : entry,
        ),
      },
    });
  });
  await openScreen(page, "sparks", "Sparks");
  await page.evaluate(() => {
    window.EventSource = class extends EventSource {
      constructor(url: string | URL, init?: EventSourceInit) {
        super(url, init);
        if (String(url).includes("/logs/stream")) {
          window.addEventListener("fixture-ready", () =>
            this.dispatchEvent(new MessageEvent("ready")),
          );
          window.addEventListener("fixture-output", () =>
            this.dispatchEvent(
              new MessageEvent("output", {
                data: JSON.stringify({
                  content: "New log while sample failed\n",
                }),
              }),
            ),
          );
        }
      }
    };
  });
  let revoked = false;
  let probes = 0;
  let streams = 0;
  await page.route("**/sparks/*/logs/stream", (route) => {
    streams++;
    return route.fulfill({
      contentType: "text/event-stream",
      body: `retry: 60000\n\nevent: ready\ndata: {}\n\nevent: output\ndata: ${JSON.stringify({ content: "INFO · Spark connected\n" + "retained line\n".repeat(80) })}\n\n`,
    });
  });
  await page.route("**/sparks/*/diagnostics", (route) => {
    probes++;
    if (probes > 1 && !revoked) return route.abort("timedout");
    return probes === 1
      ? route.fulfill({
          json: {
            status: "connected",
            protocol: 1,
            version: "test",
            round_trip_ms: 12,
            clock_offset_ms: -3,
            live: {
              clock_ms: Date.now(),
              load_1: 1.5,
              logical_cpus: 4,
              memory_total_bytes: 1024,
              memory_free_bytes: 512,
              disk_available_bytes: 128,
              disk_total_bytes: 1024,
              disk_used_bytes: 768,
            },
          },
        })
      : route.fulfill({
          status: 403,
          json: { error: "Diagnostics access denied" },
        });
  });
  await page
    .getByRole("button", { name: "View details for Europe", exact: true })
    .click();
  const drawer = page.getByRole("dialog", { name: /^Europe/ });
  const overview = drawer.getByRole("tab", { name: "Overview" });
  const diagnostics = drawer.getByRole("tab", { name: "Diagnostics" });
  await expect(overview).toHaveAttribute("aria-selected", "true");
  expect(probes).toBe(0);
  expect(streams).toBe(0);
  await overview.focus();
  await page.keyboard.press("ArrowRight");
  await expect(diagnostics).toBeFocused();
  await expect(
    drawer.getByRole("tabpanel", { name: "Diagnostics" }),
  ).toBeVisible();
  await expect(drawer.getByRole("heading", { name: /backup/i })).toHaveCount(0);
  await expect(drawer.getByText("-3 ms")).toBeVisible();
  await expect(
    drawer.getByRole("meter", { name: /Host load/ }),
  ).toHaveAttribute("value", "0.375");
  await expect(
    drawer.getByRole("meter", { name: /Host memory/ }),
  ).toHaveAttribute("value", "0.5");
  await expect(
    drawer.getByRole("meter", { name: "Spark data filesystem" }),
  ).toHaveAttribute("value", "0.75");
  await expect(
    drawer.getByRole("region", { name: /recent spark logs/i }),
  ).toBeVisible();
  await expect(
    drawer.getByRole("button", { name: "Send command" }),
  ).toHaveCount(0);
  await drawer.getByRole("button", { name: "Search Spark logs" }).click();
  await drawer
    .getByRole("textbox", { name: "Search Spark logs" })
    .fill("Spark connected");
  await expect(drawer.locator(".server-terminal-search-status")).toContainText(
    /1.*1/,
  );
  await expect(
    drawer.getByRole("button", { name: "Refresh", exact: true }),
  ).toHaveCount(0);
  await page.clock.fastForward(5000);
  await expect(drawer.getByRole("alert")).toBeVisible();
  await expect(drawer.getByText("-3 ms")).toHaveCount(0);
  const search = drawer.getByRole("textbox", { name: "Search Spark logs" });
  await expect(search).toHaveValue("Spark connected");
  await page.evaluate(() => window.dispatchEvent(new Event("fixture-output")));
  await search.fill("New log while sample failed");
  const matches = drawer.locator(".server-terminal-search-status");
  await expect(matches).toContainText(/1.*1/);
  expect(streams).toBe(1);
  await page.evaluate(() => window.dispatchEvent(new Event("fixture-ready")));
  await search.fill("Spark connected");
  await expect(matches).toContainText("No matches");
  revoked = true;
  await page.clock.fastForward(5000);
  await expect(
    drawer.getByRole("region", { name: /recent spark logs/i }),
  ).toHaveCount(0, { timeout: 10000 });
});
