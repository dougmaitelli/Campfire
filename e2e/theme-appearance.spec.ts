import type { Page } from "@playwright/test";
import { login } from "./screens";
import { test, expect, prepareScreenshot } from "./fixtures";

test("installed heading weight applies on the sign-in and public status pages", async ({
  page,
}) => {
  await page.addInitScript(() =>
    localStorage.setItem("campfire:theme", "soft-paper.json"),
  );
  await page.goto("/");
  await expect(page.locator("#auth-title")).toHaveCSS("font-weight", "600");
  await page.goto("/status/community-status");
  await expect(page.locator("#public-status-title")).toHaveCSS(
    "font-weight",
    "600",
  );
});

for (const mobile of [false, true]) {
  test.describe(`date input (${mobile ? "mobile" : "desktop"})`, () => {
    test.use({
      hasTouch: mobile,
      isMobile: mobile,
      viewport: { width: mobile ? 390 : 1280, height: 844 },
    });
    test("decorations leave the themed background visible", async ({
      page,
    }) => {
      const session = await page.request.post("/api/v1/auth/login", {
        data: { username: "admin", password: "Campfire-E2E-Password1!" },
      });
      expect(session.ok()).toBe(true);
      await page.goto("/#servers/survival/activity");
      const input = page.getByLabel("Recorded after", { exact: true });
      await expect(input).toBeVisible();
      await page.evaluate(() =>
        document.documentElement.style.setProperty(
          "--appearance-control-background",
          "linear-gradient(90deg, #302340, #456654)",
        ),
      );
      const field = page.locator(".date-time-input").filter({ has: input });
      if (mobile) {
        const placeholder = field.locator(".date-time-input-placeholder");
        await expect(placeholder).toBeVisible();
        await expect(placeholder).toHaveCSS(
          "background-color",
          "rgba(0, 0, 0, 0)",
        );
      } else {
        await input.fill("2030-01-01T10:30");
      }
      await expect(input).toHaveCSS("background-image", /linear-gradient/);
      await expect(field.locator(".date-time-input-icon")).toHaveCSS(
        "background-color",
        "rgba(0, 0, 0, 0)",
      );
    });
  });
}

async function profile(page: Page) {
  await login(page);
  await page
    .getByRole("button", { name: "Account options for Developer", exact: true })
    .click();
  await page.getByRole("button", { name: "My profile", exact: true }).click();
  const drawer = page.getByRole("dialog", { name: "My profile", exact: true });
  const picker = drawer.getByRole("combobox", { name: "Theme", exact: true });
  const choose = async (name: string) => {
    await picker.click();
    await page.getByRole("option", { name, exact: true }).click();
  };
  return {
    drawer,
    picker,
    choose,
    button: drawer
      .locator("footer")
      .getByRole("button", { name: "Cancel", exact: true }),
  };
}

test("retrying a failed theme catalog makes installed themes available", async ({
  page,
}) => {
  const catalog = "**/api/v1/public/themes";
  await page.route(catalog, (route) => route.abort());
  const { drawer, picker } = await profile(page);
  const retry = drawer.getByRole("button", { name: "Retry loading themes" });
  const message = drawer.getByText(/Installed themes could not be loaded/);
  await expect(message).toBeVisible();
  await page.unroute(catalog);
  await retry.click();
  await expect(message).toBeHidden();
  await picker.click();
  await expect(
    page.getByRole("option", { name: "Graphite Grid" }),
  ).toBeVisible();
});

test("optional version 1 appearance is loaded from disk, inherited and cleared", async ({
  page,
}) => {
  const { drawer, picker, choose, button } = await profile(page);
  await choose("Graphite Grid");
  await expect(button).toHaveCSS("border-radius", "0px");
  await expect(button).toHaveCSS("box-shadow", "none");
  await expect(picker).toHaveCSS("border-radius", "0px");
  // Exercise the browser's native file-selector pseudo-element as well as React controls.
  const fileRadius = () =>
    page.evaluate(() => {
      const input = document.createElement("input");
      input.type = "file";
      document.body.append(input);
      try {
        return getComputedStyle(input, "::file-selector-button")
          .borderTopLeftRadius;
      } finally {
        input.remove();
      }
    });
  expect(await fileRadius()).toBe("0px");
  await choose("Soft Paper");
  expect(await fileRadius()).toBe("7px");
  await expect(button).toHaveCSS("border-radius", "7px");
  await expect(button).toHaveCSS(
    "background-image",
    /linear-gradient\((?:180deg, )?rgb\(255, 253, 247\)/,
  );
  await expect(drawer).toHaveCSS("border-top-left-radius", "14px");
  await expect(drawer.getByRole("heading", { name: "My profile" })).toHaveCSS(
    "font-family",
    /Georgia/,
  );
  await picker.click();
  await expect(page.getByRole("listbox")).toHaveCSS("border-radius", "8px");
  await page.keyboard.press("Escape");
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await button.hover();
  await expect(button).toHaveCSS("transform", "matrix(1, 0, 0, 1, 0, -1)");
  await page.mouse.down();
  await expect(button).toHaveCSS("transform", "matrix(1, 0, 0, 1, 0, 1)");
  await expect(button).toHaveCSS("box-shadow", "none");
  await page.mouse.move(0, 0);
  await page.mouse.up();
  await button.focus();
  await page.keyboard.down("Space");
  await expect(button).toHaveCSS("transform", "matrix(1, 0, 0, 1, 0, 1)");
  await picker.focus();
  await page.keyboard.up("Space");
  await page.emulateMedia({ reducedMotion: "reduce", forcedColors: "active" });
  await button.hover();
  await expect(button).toHaveCSS("transform", "none");
  await picker.focus();
  await page.keyboard.press("Tab");
  const focused = page.locator(":focus-visible");
  await expect(focused).toBeVisible();
  await expect(focused).not.toHaveCSS("outline-style", "none");
  await page.emulateMedia({ forcedColors: "none" });
  await choose("Campfire (default)");
  await expect(drawer).toHaveCSS("border-top-left-radius", "0px");
  await expect(button).not.toHaveCSS("box-shadow", "none");
  await expect(page.locator("html")).not.toHaveAttribute(
    "style",
    /appearance-|font-heading/,
  );
});

test("built-in themes distinguish button depth, headings and popup surfaces", async ({
  page,
}, testInfo) => {
  const { drawer, picker, choose, button } = await profile(page);
  const heading = drawer.getByRole("heading", { name: "My profile" });
  for (const name of ["Mocha", "Parchment", "Porcelain", "Emerald"]) {
    await choose(name);
    if (name === "Emerald") {
      await expect(button).toHaveCSS("border-radius", "4px");
      await expect(button).not.toHaveCSS("box-shadow", "none");
      await expect(picker).not.toHaveCSS("border-radius", "4px");
    } else {
      await expect(button).toHaveCSS("box-shadow", "none");
    }
    if (name === "Parchment") {
      await expect(heading).toHaveCSS("font-family", /Georgia/);
      await expect(picker).not.toHaveCSS("font-family", /Georgia/);
    } else {
      await expect(heading).not.toHaveCSS("font-family", /Georgia/);
    }
    if (name === "Mocha") {
      await page.emulateMedia({ reducedMotion: "no-preference" });
      await button.hover();
      await page.mouse.down();
      await expect(button).toHaveCSS("transform", "matrix(1, 0, 0, 1, 0, 0)");
      await page.mouse.move(0, 0);
      await page.mouse.up();
      await page.emulateMedia({ reducedMotion: "reduce" });
    }
    await picker.click();
    const menu = page.getByRole("listbox");
    await expect(menu).toBeVisible();
    await expect(menu).not.toHaveCSS("box-shadow", "none");
    if (name === "Parchment")
      await expect(menu).toHaveCSS("box-shadow", /0px 4px 16px/);
    if (name === "Porcelain")
      await expect(menu).toHaveCSS("box-shadow", /0px 3px 10px/);
    await testInfo.attach(`${name} profile`, {
      body: await drawer.screenshot(),
      contentType: "image/png",
    });
    await page.keyboard.press("Escape");
  }
});

for (const [theme, width] of [
  ["Graphite Grid", 1400],
  ["Soft Paper", 390],
] as const) {
  test(`installed appearance ${theme} at ${width}px`, async ({ page }) => {
    const { drawer, choose } = await profile(page);
    await choose(theme);
    await page.setViewportSize({ width, height: 900 });
    await prepareScreenshot(page);
    await expect(drawer).toHaveScreenshot([
      "crops",
      `theme-${theme.toLowerCase().replace(" ", "-")}-profile.png`,
    ]);
  });
}
