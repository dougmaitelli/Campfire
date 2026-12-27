import type { Page, Route } from "@playwright/test";
import {
  defaultLabel,
  defaultTheme,
  Emerald,
  Fjord,
  installed,
  Mocha,
  names,
  northernLightsBase,
  Parchment,
  Porcelain,
} from "./themeNames";
import { test, expect } from "./fixtures";
import { login, openServerTab } from "./screens";

async function seedTheme(page: Page, baseURL: string, theme: string) {
  await page.addInitScript(
    ({ origin, theme }) => {
      if (window === window.top && location.origin === origin)
        localStorage.setItem("campfire:theme", theme);
    },
    { origin: new URL(baseURL).origin, theme },
  );
}

const themeSheet = "link[rel='stylesheet'][href*='/assets/theme-']";

for (const [selection, base, background] of [
  [null, defaultTheme, "rgb(24, 25, 27)"],
  [Parchment, Parchment, "rgb(246, 242, 233)"],
  ["northern-lights.json", northernLightsBase, "rgb(16, 38, 34)"],
] as const) {
  test(`startup loads only the stylesheet for ${selection ?? "the default theme"}`, async ({
    page,
    baseURL,
  }) => {
    if (selection) await seedTheme(page, baseURL!, selection);
    const requests: string[] = [];
    page.on("request", (request) => {
      const { pathname } = new URL(request.url());
      if (/\/assets\/theme-.*\.css$/.test(pathname)) requests.push(pathname);
    });
    await page.goto("/");
    await expect(page.locator("#auth-title")).toBeVisible();
    await expect(page.locator("body")).toHaveCSS(
      "background-color",
      background,
    );
    await expect(page.locator("html")).toHaveAttribute("data-theme", base);
    if (selection === null) {
      const color = await page
        .locator('meta[name="theme-color"]')
        .getAttribute("content");
      expect(color).toMatch(/^#[a-f\d]{6}$/i);
      const manifest = await page.request.get("/manifest.webmanifest");
      expect(await manifest.json()).toMatchObject({
        theme_color: color,
        background_color: color,
      });
    }
    const sheet = page.locator(themeSheet);
    await expect(sheet).toHaveCount(1);
    await expect(sheet).toHaveAttribute(
      "href",
      new RegExp(`/assets/theme-${base}-[^/]+\\.css$`),
    );
    expect(requests).toEqual([
      await sheet.evaluate(
        (link: HTMLLinkElement) => new URL(link.href).pathname,
      ),
    ]);
  });
}

async function openProfile(page: Page) {
  await page
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  await page.getByRole("button", { name: "My profile", exact: true }).click();
}

test("a delayed stylesheet leaves the current theme visible and cannot override a later choice", async ({
  page,
}) => {
  await login(page);
  await openProfile(page);
  const picker = page.getByRole("combobox", { name: "Theme", exact: true });
  const root = page.locator("html");
  const body = page.locator("body");
  const savedTheme = () =>
    page.evaluate(() => localStorage.getItem("campfire:theme"));
  const original = await savedTheme();
  let route!: Route;
  await page.route(`**/assets/theme-${Parchment}-*.css`, (request) => {
    route = request;
  });
  await picker.click();
  await page
    .getByRole("option", { name: names[Parchment]!, exact: true })
    .click();
  await expect.poll(() => route).toBeDefined();
  try {
    await expect(root).toHaveAttribute("data-theme", defaultTheme);
    await expect(body).toHaveCSS("background-color", "rgb(24, 25, 27)");
    expect(await savedTheme()).toBe(original);
    await picker.click();
    await page
      .getByRole("option", { name: names[Fjord]!, exact: true })
      .click();
    await expect(root).toHaveAttribute("data-theme", Fjord);
    await expect(body).toHaveCSS("background-color", "rgb(16, 27, 40)");
  } finally {
    await route.continue();
  }
  const response = await route.request().response();
  expect(response?.ok()).toBe(true);
  await response!.finished();
  // Let the browser dispatch the stylesheet load and paint the result.
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  );
  await expect(picker).toHaveText(names[Fjord]!);
  expect(await savedTheme()).toBe(Fjord);
  await expect(root).toHaveAttribute("data-theme", Fjord);
  await expect(body).toHaveCSS("background-color", "rgb(16, 27, 40)");
});

test("profile retries unavailable themes and distinguishes colliding names", async ({
  page,
  baseURL,
}) => {
  let attempts = 0;
  let online = false;
  await seedTheme(page, baseURL!, "first.json");
  await page.route("**/api/v1/public/themes", (route) => {
    attempts++;
    if (!online) return route.abort("timedout");
    return route.fulfill({
      json: ["first", "second"].map((file, i) => ({
        file: `${file}.json`,
        name: names[Fjord],
        version: 1,
        base: Fjord,
        tokens: {
          bg: i === 0 ? "#123456" : "#654321",
          "sidebar-background":
            i === 0 ? "#123456" : "linear-gradient(135deg, #294849, #142332)",
        },
      })),
    });
  });
  await login(page);
  const startupAttempts = attempts;
  await openProfile(page);
  const retry = page.getByRole("button", { name: "Retry loading themes" });
  await expect(retry).toBeVisible();
  expect(attempts).toBeGreaterThan(startupAttempts);
  online = true;
  await retry.click();
  const picker = page.getByRole("combobox", { name: "Theme", exact: true });
  await expect(picker).toHaveText(`${names[Fjord]} (first.json)`);
  const sidebar = page.locator(".desktop-sidebar");
  await expect(sidebar).toHaveCSS("background-image", "none");
  await expect(sidebar).toHaveCSS("background-color", "rgb(18, 52, 86)");
  await expect(page.locator("body")).toHaveCSS(
    "background-color",
    "rgb(18, 52, 86)",
  );
  await picker.click();
  await expect(
    page.getByRole("option", { name: names[Fjord]!, exact: true }),
  ).toBeVisible();
  await page
    .getByRole("option", { name: `${names[Fjord]} (second.json)`, exact: true })
    .click();
  await expect(page.locator("body")).toHaveCSS(
    "background-color",
    "rgb(101, 67, 33)",
  );
  await expect(sidebar).toHaveCSS(
    "background-image",
    /linear-gradient\(135deg/,
  );
  await picker.click();
  await page.getByRole("option", { name: names[Fjord]!, exact: true }).click();
  await expect(sidebar).toHaveCSS("background-image", /radial-gradient/);
});

for (const [kind, background] of [
  ["solid", "#123456"],
  ["gradient", "linear-gradient(90deg, #123456, #abcdef)"],
] as const) {
  test(`buttons share the ${kind} theme surface across variants and states`, async ({
    page,
    baseURL,
  }) => {
    await seedTheme(page, baseURL!, "buttons.json");
    await page.route("**/api/v1/public/themes", (route) =>
      route.fulfill({
        json: [
          {
            file: "buttons.json",
            name: "Buttons",
            version: 1,
            base: Fjord,
            tokens: {
              "button-background": background,
            },
          },
        ],
      }),
    );
    await login(page);
    const sample = page.locator("#button-gradient-sample");
    await page.evaluate(() => {
      const button = document.createElement("button");
      button.id = "button-gradient-sample";
      button.className = "button";
      button.textContent = "Sample";
      document.body.prepend(button);
    });
    // The last layer is the theme surface; a uniform tint distinguishes states.
    const base =
      kind === "solid"
        ? "none"
        : "linear-gradient(90deg, rgb(18, 52, 86), rgb(171, 205, 239))";
    const image = () =>
      sample.evaluate((el) => getComputedStyle(el).backgroundImage);
    await expect(sample).toHaveCSS("background-image", `none, ${base}`);
    if (kind === "solid")
      await expect(sample).toHaveCSS("background-color", "rgb(18, 52, 86)");
    await sample.evaluate((el) => el.classList.add("button-danger"));
    const danger = await image();
    expect(
      danger.startsWith("linear-gradient(") && danger.endsWith(`, ${base}`),
    ).toBe(true);
    await sample.hover();
    await page.mouse.down();
    expect((await image()).endsWith(`, ${base}`)).toBe(true);
    await expect(sample).toHaveCSS("box-shadow", /inset/);
    await page.mouse.up();
    await sample.evaluate((el) => el.setAttribute("disabled", ""));
    const disabled = await image();
    expect(disabled).not.toBe(danger);
    expect(
      disabled.startsWith("linear-gradient(") && disabled.endsWith(`, ${base}`),
    ).toBe(true);
    await expect(page.locator(".desktop-sidebar")).toHaveCSS(
      "background-image",
      /radial-gradient/,
    );
  });
}

test("profile themes recolor the panel and persist across reloads and tabs", async ({
  page,
  context,
}) => {
  await login(page);
  const root = page.locator("html");
  await expect(root).toHaveAttribute("data-theme", defaultTheme);
  await expect(page.locator("body")).toHaveCSS(
    "background-color",
    "rgb(24, 25, 27)",
  );
  const other = await context.newPage();
  try {
    await other.goto(page.url());
    await expect(other.locator("html")).toHaveAttribute(
      "data-theme",
      defaultTheme,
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
    await openProfile(page);
    const picker = page.getByRole("combobox", { name: "Theme", exact: true });
    const change = async (name: string) => {
      await picker.click();
      await page.getByRole("option", { name, exact: true }).click();
    };
    const sidebar = page.locator(".desktop-sidebar");
    const cancelButton = page
      .getByRole("dialog")
      .locator("footer")
      .getByRole("button", { name: "Cancel", exact: true });
    await change(names[Parchment]!);
    await expect(cancelButton).toHaveCSS(
      "background-color",
      "rgb(255, 253, 247)",
    );
    await expect(cancelButton).not.toHaveCSS("background-image", /gradient/);
    await expect(sidebar).toHaveCSS("background-image", "none");
    await expect(root).toHaveCSS("color-scheme", "light");
    await expect(page.locator("body")).toHaveCSS(
      "background-color",
      "rgb(246, 242, 233)",
    );
    await expect(other.locator("html")).toHaveAttribute(
      "data-theme",
      Parchment,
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
    for (const [theme, scheme, background] of [
      [Mocha, "dark", "rgb(30, 30, 46)"],
      [Emerald, "dark", "rgb(16, 37, 30)"],
      [Porcelain, "light", "rgb(238, 243, 248)"],
    ] as const) {
      await change(names[theme]!);
      await expect(root).toHaveAttribute("data-theme", theme);
      if (theme === Emerald) {
        await expect(cancelButton).toHaveCSS(
          "background-image",
          /linear-gradient/,
        );
      } else {
        await expect(cancelButton).not.toHaveCSS(
          "background-image",
          /gradient/,
        );
        await expect(cancelButton).toHaveCSS(
          "background-color",
          theme === Mocha ? "rgb(39, 39, 56)" : "rgb(252, 253, 255)",
        );
      }
      await expect(sidebar).toHaveCSS(
        "background-image",
        theme === Emerald ? /radial-gradient/ : "none",
      );
      await expect(root).toHaveCSS("color-scheme", scheme);
      await expect(page.locator("body")).toHaveCSS(
        "background-color",
        background,
      );
      await expect(other.locator("html")).toHaveAttribute("data-theme", theme);
    }
    await change(names[Fjord]!);
    await expect(root).toHaveCSS("color-scheme", "dark");
    await page.reload();
    await expect(root).toHaveAttribute("data-theme", Fjord);
    await expect(page.locator("body")).toHaveCSS(
      "background-color",
      "rgb(16, 27, 40)",
    );
    await openProfile(page);
    await expect(picker).toHaveText(names[Fjord]!);
    await change(installed.northernLights);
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
    await openProfile(page);
    await expect(picker).toHaveText(installed.northernLights);
    await change(installed.softPaper);
    await expect(output.locator(".xterm-rows")).toHaveCSS(
      "font-family",
      /^"?Consolas"?, monospace$/,
    );
    await expect(counter).toHaveText("2 / 3");
    expect(streams).toBe(originalStreams);
    await change(defaultLabel);
    await expect(other.locator("html")).toHaveAttribute(
      "data-theme",
      defaultTheme,
    );
  } finally {
    await other.close();
  }
});
