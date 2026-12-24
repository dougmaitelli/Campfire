import { test, expect, screenshot } from "./fixtures";
import { login } from "./screens";

test("recovery sign-in is offered only after the password step and preserves the credentials", async ({
  page,
}) => {
  let attempts = 0;
  await page.route("**/api/v1/auth/login", async (route) => {
    attempts++;
    expect(route.request().postDataJSON()).toEqual({
      username: "admin",
      password: "Campfire-E2E-Password1!",
      ...(attempts === 1
        ? {}
        : { code: "saved-recovery-code", stay_signed_in: true }),
    });
    await route.fulfill({
      status: 401,
      json:
        attempts === 1
          ? { code: "auth.mfa_required", two_factor_required: true }
          : { error: "Invalid recovery code" },
    });
  });
  await page.goto("/");
  const lost = page.getByRole("button", { name: "Lost your authenticator?" });
  const sessionChoice = page.getByRole("checkbox", {
    name: "Stay signed in on this device",
  });
  await expect(sessionChoice).not.toBeChecked();
  await expect(lost).toHaveCount(0);
  await page
    .getByLabel("Password", { exact: true })
    .fill("Campfire-E2E-Password1!");
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(
    page.getByLabel("Authenticator code", { exact: true }),
  ).toBeVisible();
  await sessionChoice.check();
  await lost.click();
  await expect(
    page.getByLabel("Authenticator code", { exact: true }),
  ).toHaveCount(0);
  await page
    .getByLabel("Recovery code", { exact: true })
    .fill("saved-recovery-code");
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("alert")).toContainText("Invalid recovery code");
  await page.getByRole("button", { name: "Use an authenticator code" }).click();
  await expect(page.getByLabel("Recovery code", { exact: true })).toHaveCount(
    0,
  );
  await expect(
    page.getByLabel("Authenticator code", { exact: true }),
  ).toHaveValue("");
  expect(attempts).toBe(2);
});

test("sidebar version is stable for screenshot tests after login and reload", async ({
  page,
}) => {
  await login(page);
  const version = page.locator(".brand-version:visible");
  await expect(version).toHaveText("v1.0.0");
  await expect(version).toHaveAttribute("title", "v1.0.0");
  await page.reload();
  await expect(version).toHaveText("v1.0.0");
});

test("mobile login supports password visibility and keyboard submission", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "Sign in", exact: true }),
  ).toBeVisible();
  await screenshot(page, "login-mobile.png");
  const password = page.getByLabel("Password", { exact: true });
  await password.fill("Campfire-E2E-Password1!");
  await page
    .getByRole("button", { name: "Show password", exact: true })
    .click();
  await expect(password).toHaveAttribute("type", "text");
  await expect(password).toHaveValue("Campfire-E2E-Password1!");
  await page
    .getByRole("button", { name: "Hide password", exact: true })
    .click();
  await expect(password).toHaveAttribute("type", "password");
  await page.setViewportSize({ width: 320, height: 568 });
  await password.press("Enter");
  await page
    .getByRole("button", { name: "Open navigation", exact: true })
    .click();
  await expect(
    page.getByRole("navigation", { name: "Main navigation" }),
  ).toBeVisible();
});

for (const localLogin of [false, true]) {
  test(`OIDC login with local login ${localLogin ? "enabled" : "disabled"}`, async ({
    page,
  }) => {
    await page.route("**/api/v1/auth/session", (route) =>
      route.fulfill({
        json: {
          authenticated: false,
          setup_required: false,
          local_login: localLogin,
          login_providers: [
            {
              id: "oidc",
              name: "OpenID Connect",
              linked: false,
              auto_link_email: false,
            },
          ],
        },
      }),
    );
    await page.goto("/");
    const provider = page.getByRole("link", {
      name: "Sign in with OIDC",
    });
    await expect(provider).toHaveAttribute("href", "/api/v1/auth/oidc/start");
    await expect(page.getByLabel("Username", { exact: true })).toHaveCount(
      localLogin ? 1 : 0,
    );
    await expect(page.getByLabel("Password", { exact: true })).toHaveCount(
      localLogin ? 1 : 0,
    );
    await expect(page.getByText(/Forgot your password/)).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "Lost your authenticator?" }),
    ).toHaveCount(0);
    await expect(
      page.getByText("or use your username", { exact: true }),
    ).toHaveCount(localLogin ? 1 : 0);
    const sessionChoice = page.getByRole("checkbox", {
      name: "Stay signed in on this device",
    });
    await expect(sessionChoice).not.toBeChecked();
    await page.goto("/#notifications");
    await expect(provider).toHaveAttribute(
      "href",
      "/api/v1/auth/oidc/start?inbox=true",
    );
    await page.goto("/");
    const state = localLogin ? "combined" : "oidc";
    await screenshot(page, `login-${state}.png`);
    await page.setViewportSize({ width: 375, height: 812 });
    await screenshot(page, `login-${state}-mobile.png`);
    await page.setViewportSize({ width: 320, height: 568 });
    await page.goto("/?oidc_error=failed#notifications");
    await expect(page.getByRole("alert")).toContainText("OIDC sign-in failed");
    if (localLogin) await screenshot(page, "login-oidc-error-mobile.png");
    await expect(sessionChoice).not.toBeChecked();
    await sessionChoice.check();
    await expect(provider).toHaveCount(0);
    await page.route("**/api/v1/auth/oidc/start", async (route) => {
      const request = route.request();
      expect(request.method()).toBe("POST");
      expect(request.headers().origin).toBe(new URL(page.url()).origin);
      expect(request.postDataJSON()).toEqual({
        stay_signed_in: true,
        inbox: true,
      });
      await route.fulfill({ json: { url: "/provider" } });
    });
    await page.route("**/provider", (route) =>
      route.fulfill({
        contentType: "text/html",
        body: "<h1>Identity provider</h1>",
      }),
    );
    await page.getByRole("button", { name: "Sign in with OIDC" }).click();
    await expect(
      page.getByRole("heading", { name: "Identity provider" }),
    ).toBeVisible();
    await page.goto(
      "/?oidc_error=remembered_authentication_unavailable&from=push#notifications",
    );
    await expect(page.getByRole("alert")).toContainText(
      "Try signing in again without selecting “Stay signed in on this device”",
    );
    await expect(sessionChoice).not.toBeChecked();
    await expect(provider).toHaveAttribute(
      "href",
      "/api/v1/auth/oidc/start?inbox=true",
    );
    if (localLogin) {
      await page
        .getByLabel("Password", { exact: true })
        .fill("Campfire-E2E-Password1!");
      await page.getByRole("button", { name: "Sign in", exact: true }).click();
      await expect(
        page.getByRole("heading", { name: "Notifications", level: 1 }),
      ).toBeVisible();
      await expect(page).toHaveURL(/\/\?from=push#notifications$/);
      await expect(page.getByText(/OIDC failed/)).toHaveCount(0);
    }
  });
}

test("a changed plugin issuer requires a fresh sign-in choice before redirecting", async ({
  page,
}) => {
  const provider = {
    id: "example.login",
    name: "Team ID",
    issuer: "https://login.example.org/tenant-a",
    revision: "original",
    linked: false,
    auto_link_email: false,
  };
  const changed = {
    ...provider,
    issuer: "https://login.example.org/tenant-b",
    revision: "replacement",
  };
  const starts: string[] = [];
  const url = `${changed.issuer}/authorize`;
  await page.route("**/api/v1/auth/session", (route) =>
    route.fulfill({
      json: {
        authenticated: false,
        setup_required: false,
        local_login: true,
        login_providers: [starts.length ? changed : provider],
      },
    }),
  );
  await page.route("**/api/v1/auth/plugins/example.login/start", (route) => {
    const request = route.request();
    expect(request.method()).toBe("POST");
    const { inbox, revision } = request.postDataJSON();
    expect(inbox).toBe(true);
    starts.push(revision);
    return starts.length === 1
      ? route.fulfill({ status: 409, json: { code: "plugin.conflict" } })
      : route.fulfill({ json: { url } });
  });
  await page.route(url, (route) =>
    route.fulfill({ contentType: "text/html", body: "<h1>Team ID</h1>" }),
  );

  await page.goto("/#notifications");
  const choice = (issuer: string) =>
    page.getByRole("button", { name: `Sign in with Team ID ${issuer}` });
  await choice(provider.issuer).click();
  await expect(page.getByRole("alert")).toContainText("choose again");
  await expect(choice(provider.issuer)).toHaveCount(0);
  await expect(choice(changed.issuer)).toBeVisible();
  await expect(page).toHaveURL("/#notifications");
  expect(starts).toEqual([provider.revision]);

  await choice(changed.issuer).click();
  await expect(page).toHaveURL(url);
  expect(starts).toEqual([provider.revision, changed.revision]);
});

test("administrator setup keeps all fields accessible on desktop and mobile", async ({
  page,
}) => {
  await page.route("**/api/v1/auth/session", (route) =>
    route.fulfill({
      json: {
        authenticated: false,
        setup_required: true,
        local_login: true,
        login_providers: [
          {
            id: "oidc",
            name: "OpenID Connect",
            linked: false,
            auto_link_email: false,
          },
        ],
      },
    }),
  );
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "Set up your administrator" }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Sign in with OIDC" }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("checkbox", { name: "Stay signed in on this device" }),
  ).toHaveCount(0);
  await screenshot(page, "login-setup.png");
  await page.setViewportSize({ width: 375, height: 812 });
  await screenshot(page, "login-setup-mobile.png");
  await page.getByLabel("Setup token").fill("setup-token");
  await page.getByLabel("Email address").fill("admin@example.test");
  await page
    .getByLabel("Password", { exact: true })
    .fill("A long test passphrase1!");
  await page
    .getByLabel("Confirm password", { exact: true })
    .fill("a different passphrase");
  await page.getByRole("button", { name: "Create administrator" }).click();
  await expect(page.getByRole("alert")).toHaveText(
    "The passwords do not match.",
  );
  await page
    .getByLabel("Confirm password", { exact: true })
    .fill("A long test passphrase1!");
  await page.route("**/api/v1/auth/setup", async (route) => {
    expect(route.request().postDataJSON()).toEqual({
      username: "admin",
      password: "A long test passphrase1!",
      setup_token: "setup-token",
      email: "admin@example.test",
    });
    await route.fulfill({
      status: 400,
      json: { error: "The setup token is invalid." },
    });
  });
  await page.getByRole("button", { name: "Create administrator" }).click();
  await expect(page.getByRole("alert")).toHaveText(
    "The setup token is invalid.",
  );
});
