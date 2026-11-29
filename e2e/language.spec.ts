import { test, expect, pageFixture } from "./fixtures";
import { login } from "./screens";

test("browser-default language uses the first supported preference for login and inbox metadata", async ({
  page,
}) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "language", { get: () => "fr-FR" });
    Object.defineProperty(navigator, "languages", {
      get: () => ["fr-FR", "pt-BR", "en"],
    });
  });
  const signIn = page.waitForRequest((req) =>
    req.url().endsWith("/api/v1/auth/login"),
  );
  await page.goto("/");
  await page.getByLabel("Nome de usuário", { exact: true }).fill("admin");
  await page
    .getByLabel("Senha", { exact: true })
    .fill("Campfire-E2E-Password1!");
  await page.getByRole("button", { name: "Entrar", exact: true }).click();
  await expect(
    page.getByRole("navigation", { name: "Navegação principal" }),
  ).toBeVisible();
  expect((await signIn).headers()["accept-language"]).toBe("pt");
  await expect(page.locator("html")).toHaveAttribute("lang", "pt");
  await page.route("**/api/v1/notifications?**", (route) =>
    route.fulfill({
      json: pageFixture([
        {
          id: 1,
          target_type: "account",
          target_id: "1",
          kind: "recovery",
          severity: "success",
          title: "Servidor recuperado",
          body: "Monitoramento normal",
          created_at: 1,
          read_at: 0,
        },
      ]),
    }),
  );
  await page.goto("/#notifications");
  await expect(page.getByText(/Sucesso · Recuperação/)).toBeVisible();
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
  await page.getByRole("option", { name: /^português$/i }).click();
  await page.getByRole("button", { name: "Save profile" }).click();
  await expect(page.locator("html")).toHaveAttribute("lang", "pt");
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("lang", "pt");
  await page
    .getByRole("button", { name: "Opções da conta de Developer" })
    .click();
  const profile = page.waitForRequest((req) =>
    req.url().endsWith("/api/v1/auth/profile"),
  );
  await page.getByRole("button", { name: "Meu perfil", exact: true }).click();
  expect((await profile).headers()["accept-language"]).toBe("pt");
  await expect(
    page.getByRole("combobox", { name: "Idioma", exact: true }),
  ).toContainText(/português/i);
});
