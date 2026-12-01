import { test, expect } from "./fixtures";
import { login, openServerTab } from "./screens";

test("profile retries unavailable themes and distinguishes colliding names", async ({
  page,
}) => {
  let attempts = 0;
  let online = false;
  await page.addInitScript(() =>
    localStorage.setItem("campfire:theme", "first.json"),
  );
  await page.route("**/api/v1/public/themes", (route) => {
    attempts++;
    if (!online) return route.abort("timedout");
    return route.fulfill({
      json: ["first", "second"].map((file, i) => ({
        file: `${file}.json`,
        name: "Fjord",
        version: 1,
        base: "fjord",
        tokens: { bg: i === 0 ? "#123456" : "#654321" },
      })),
    });
  });
  await login(page);
  const startupAttempts = attempts;
  await page
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  await page.getByRole("button", { name: "My profile", exact: true }).click();
  const retry = page.getByRole("button", { name: "Retry loading themes" });
  await expect(retry).toBeVisible();
  expect(attempts).toBeGreaterThan(startupAttempts);
  online = true;
  await retry.click();
  const picker = page.getByRole("combobox", { name: "Theme", exact: true });
  await expect(picker).toHaveText("Fjord (first.json)");
  await expect(page.locator("body")).toHaveCSS(
    "background-color",
    "rgb(18, 52, 86)",
  );
  await picker.click();
  await expect(
    page.getByRole("option", { name: "Fjord", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("option", { name: "Fjord (second.json)", exact: true })
    .click();
  await expect(page.locator("body")).toHaveCSS(
    "background-color",
    "rgb(101, 67, 33)",
  );
});

test("profile themes recolor the panel and persist across reloads and tabs", async ({
  page,
  context,
}) => {
  await login(page);
  const root = page.locator("html");
  await expect(root).toHaveAttribute("data-theme", "campfire");
  await expect(page.locator("body")).toHaveCSS(
    "background-color",
    "rgb(28, 28, 24)",
  );
  const other = await context.newPage();
  try {
    await other.goto(page.url());
    await expect(other.locator("html")).toHaveAttribute(
      "data-theme",
      "campfire",
    );
    let streams = 0;
    other.on("request", (r) => {
      if (r.url().endsWith("/console/stream")) streams++;
    });
    await other.route("**/console/stream", (route) =>
      route.fulfill({
        contentType: "text/event-stream",
        body: `retry: 60000\n\nevent: ready\ndata: {}\n\nevent: output\ndata: ${JSON.stringify({ content: "X\n\x1b[37;40mY\x1b[0m\n\x1b[37mZ\x1b[0m\nmatch\nmatch\nmatch\n" })}\n\n`,
      }),
    );
    await openServerTab(other, "console", "Console", false);
    const output = other.getByRole("region", { name: "Console output" });
    await expect(output).toContainText("match");
    await other
      .getByRole("button", { name: "Search console", exact: true })
      .click();
    await other
      .getByRole("textbox", { name: "Search console", exact: true })
      .fill("match");
    const counter = other.locator(
      ".server-terminal-search-status [role=status]",
    );
    await expect(counter).toHaveText("1 / 3");
    await other.getByRole("button", { name: "Next", exact: true }).click();
    await expect(counter).toHaveText("2 / 3");
    const originalStreams = streams;
    expect(originalStreams).toBeGreaterThan(0);
    const openProfile = async () => {
      await page
        .getByRole("button", {
          name: "Account options for Developer",
          exact: true,
        })
        .click();
      await page
        .getByRole("button", { name: "My profile", exact: true })
        .click();
    };
    await openProfile();
    const picker = page.getByRole("combobox", { name: "Theme", exact: true });
    const change = async (name: string) => {
      await picker.click();
      await page.getByRole("option", { name, exact: true }).click();
    };
    await change("Parchment");
    await expect(root).toHaveCSS("color-scheme", "light");
    await expect(page.locator("body")).toHaveCSS(
      "background-color",
      "rgb(246, 242, 233)",
    );
    await expect(other.locator("html")).toHaveAttribute(
      "data-theme",
      "parchment",
    );
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute(
      "content",
      "#f6f2e9",
    );
    await expect(output.locator(".xterm-rows")).toHaveCSS(
      "color",
      "rgb(48, 43, 36)",
    );
    await expect(counter).toHaveText("2 / 3");
    const rows = output.locator(".xterm-rows");
    const glyph = (letter: string) =>
      rows
        .locator("span")
        .filter({ hasText: new RegExp(`^${letter}$`) })
        .last();
    await expect(glyph("X")).toHaveCSS("color", "rgb(48, 43, 36)");
    await expect(glyph("Y")).toHaveCSS("color", "rgb(236, 227, 206)");
    await expect(glyph("Y")).toHaveCSS("background-color", "rgb(64, 55, 47)");
    // Check the rendered ANSI white glyph against the default light background.
    const contrast = await glyph("Z").evaluate((el) => {
      const luminance = (rgb: number[]) =>
        rgb
          .map((x) => x / 255)
          .map((x) => (x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4))
          .reduce((sum, x, i) => sum + x * [0.2126, 0.7152, 0.0722][i]!, 0);
      const fg = luminance(
        getComputedStyle(el).color.match(/\d+/g)!.map(Number),
      );
      const bg = luminance([250, 248, 242]);
      return (bg + 0.05) / (fg + 0.05);
    });
    expect(contrast).toBeGreaterThanOrEqual(4.5);
    expect(streams).toBe(originalStreams);
    for (const [name, scheme, background] of [
      ["Mocha", "dark", "rgb(30, 30, 46)"],
      ["Emerald", "dark", "rgb(16, 37, 30)"],
      ["Porcelain", "light", "rgb(238, 243, 248)"],
    ] as const) {
      await change(name);
      await expect(root).toHaveCSS("color-scheme", scheme);
      await expect(page.locator("body")).toHaveCSS(
        "background-color",
        background,
      );
      await expect(other.locator("html")).toHaveAttribute(
        "data-theme",
        name.toLowerCase(),
      );
    }
    await change("Fjord");
    await expect(root).toHaveCSS("color-scheme", "dark");
    await page.reload();
    await expect(root).toHaveAttribute("data-theme", "fjord");
    await expect(page.locator("body")).toHaveCSS(
      "background-color",
      "rgb(16, 27, 40)",
    );
    await openProfile();
    await expect(picker).toHaveText("Fjord");
    await change("Northern Lights");
    await expect(page.locator("body")).toHaveCSS(
      "background-color",
      "rgb(16, 38, 34)",
    );
    await expect(other.locator("body")).toHaveCSS(
      "background-color",
      "rgb(16, 38, 34)",
    );
    await expect(root).toHaveCSS("color-scheme", "dark");
    await page.reload();
    await openProfile();
    await expect(picker).toHaveText("Northern Lights");
    await change("Campfire (default)");
    await expect(other.locator("html")).toHaveAttribute(
      "data-theme",
      "campfire",
    );
  } finally {
    await other.close();
  }
});
