import { test, expect, pageFixture, screenshot } from "./fixtures";
import { login } from "./screens";
import { readdirSync, readFileSync } from "node:fs";
import type english from "../web/src/i18n/locales/en.json";
import { defaultTheme, names } from "./themeNames";
const dir = new URL("../web/src/i18n/locales/", import.meta.url);
const file = readdirSync(dir)
  .sort()
  .find((f) => f.endsWith(".json") && f !== "en.json");
if (!file) throw new Error("Language preference tests need a second catalog");
const language = file.slice(0, -5);
const labels: typeof english = JSON.parse(
  readFileSync(new URL(file, dir), "utf8"),
);
const languageName = new Intl.DisplayNames([language], { type: "language" }).of(
  language,
)!;

test("browser-default language uses the first supported preference for login and inbox metadata", async ({
  page,
}) => {
  await page.addInitScript((preferred: string) => {
    Object.defineProperty(navigator, "language", { get: () => "zxx" });
    Object.defineProperty(navigator, "languages", {
      get: () => ["zxx", preferred, "en"],
    });
  }, language);
  const signIn = page.waitForRequest((req) =>
    req.url().endsWith("/api/v1/auth/login"),
  );
  await page.goto("/");
  await page
    .getByLabel(labels.authenticationPage.username, { exact: true })
    .fill("admin");
  await page
    .getByLabel(labels.authenticationPage.password, { exact: true })
    .fill("Campfire-E2E-Password1!");
  await page
    .getByRole("button", {
      name: labels.authenticationPage.signIn,
      exact: true,
    })
    .click();
  await expect(
    page.getByRole("navigation", { name: labels.sidebar.mainNavigation }),
  ).toBeVisible();
  expect((await signIn).headers()["accept-language"]).toBe(language);
  await expect(page.locator("html")).toHaveAttribute("lang", language);
  await page.route("**/api/v1/notifications?**", (route) =>
    route.fulfill({
      json: pageFixture([
        {
          id: 1,
          target_type: "account",
          target_id: "1",
          kind: "recovery",
          severity: "success",
          title: "Recovery fixture",
          body: "Monitoring fixture",
          created_at: 1,
          read_at: 0,
        },
      ]),
    }),
  );
  await page.goto("/#notifications");
  await expect(
    page.getByText(
      `${labels.notificationsPage.severitySuccess} · ${labels.notificationsPage.kindRecovery}`,
    ),
  ).toBeVisible();
});

test("profile language persists on the account and sets the panel request language", async ({
  page,
}) => {
  await login(page);
  await page
    .getByRole("button", { name: "Account options for Developer" })
    .click();
  await page.getByRole("button", { name: "My profile", exact: true }).click();
  await page.getByRole("combobox", { name: "Language", exact: true }).click();
  await page.getByRole("option", { name: languageName, exact: true }).click();
  await page.getByRole("button", { name: "Save profile" }).click();
  await expect(page.locator("html")).toHaveAttribute("lang", language);
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("lang", language);
  await page
    .getByRole("button", {
      name: labels.accountMenu.accountOptionsFor.replace(
        "{{name}}",
        "Developer",
      ),
    })
    .click();
  const profile = page.waitForRequest((req) =>
    req.url().endsWith("/api/v1/auth/profile"),
  );
  await page
    .getByRole("button", { name: labels.profile.title, exact: true })
    .click();
  expect((await profile).headers()["accept-language"]).toBe(language);
  await expect(
    page.getByRole("combobox", { name: labels.profile.language, exact: true }),
  ).toContainText(languageName);
  await page.setViewportSize({ width: 320, height: 844 });
  await screenshot(
    page,
    `profile-${language}-mobile.png`,
    page.getByRole("dialog", { name: labels.profile.title, exact: true }),
  );
  await page.getByRole("combobox", { name: labels.appearance.theme }).click();
  for (const [theme, label] of Object.entries(names)) {
    const name =
      theme === defaultTheme
        ? labels.appearance.defaultTheme.replace("{{name}}", label)
        : label;
    await expect(page.getByRole("option", { name, exact: true })).toBeVisible();
  }
});
