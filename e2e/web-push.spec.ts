import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";
import { login } from "./screens";

// Headless Shell has no platform notification service; full Chromium does.
test.use({ channel: "chromium", serviceWorkers: "allow" });

async function openProfile(page: Page) {
  await page
    .getByRole("button", { name: "Account options for Developer" })
    .click();
  await page.getByRole("button", { name: "My profile", exact: true }).click();
  return page.getByRole("dialog", { name: "My profile", exact: true });
}

test("only the installed app offers the current-device push preference", async ({
  page,
}) => {
  await login(page);
  const profile = await openProfile(page);
  const preference = profile.getByRole("switch", {
    name: "Push notifications on this device",
  });
  await expect(profile).toBeVisible();
  await expect(preference).toHaveCount(0);

  // Chromium automation runs in a tab; simulate the Home Screen launch signal.
  await page.addInitScript(() =>
    Object.defineProperty(navigator, "standalone", { value: true }),
  );
  await page.reload();
  await page.getByRole("button", { name: "Not now", exact: true }).click();
  await page.reload();
  await openProfile(page);
  await expect(preference).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Enable notifications", exact: true }),
  ).toHaveCount(0);
  await expect(preference).not.toBeChecked();
  expect(await page.evaluate(() => Notification.permission)).toBe("default");
});

test("the push worker shows a private notification with the panel closed", async ({
  page,
  context,
  baseURL,
}) => {
  const origin = new URL(baseURL!).origin;
  await context.grantPermissions(["notifications"], { origin });
  await page.goto("/");
  const inspector = await context.newPage();
  await inspector.goto("/favicon.png");
  const cdp = await context.newCDPSession(inspector);
  let registrationID = "";
  cdp.on("ServiceWorker.workerRegistrationUpdated", ({ registrations }) => {
    const registration = registrations.find(
      (entry) => !entry.isDeleted && entry.scopeURL === `${origin}/`,
    );
    if (registration) registrationID = registration.registrationId;
  });
  await cdp.send("ServiceWorker.enable");
  await page.evaluate(async () => {
    await navigator.serviceWorker.register("/service-worker.js");
  });
  // `ready` can resolve while the worker is still activating.
  await page.waitForFunction(async () => {
    const registration = await navigator.serviceWorker.ready;
    return registration.active?.state === "activated";
  });
  await page.close();
  await expect.poll(() => registrationID).not.toBe("");
  // CDP acknowledges delivery before the worker finishes showNotification.
  // Wait for the push event's lifetime promises before reading notifications.
  let completed = false;
  cdp.on("BackgroundService.backgroundServiceEventReceived", (event) => {
    const entry = event.backgroundServiceEvent;
    if (
      entry.serviceWorkerRegistrationId === registrationID &&
      entry.eventName === "Push event completed"
    ) {
      completed = true;
    }
  });
  const service = "pushMessaging";
  await cdp.send("BackgroundService.startObserving", { service });
  await cdp.send("BackgroundService.setRecording", {
    service,
    shouldRecord: true,
  });
  // Inject at Chromium's push boundary instead of depending on a live vendor.
  await cdp.send("ServiceWorker.deliverPushMessage", {
    origin,
    registrationId: registrationID,
    data: JSON.stringify({ id: 41, body: "private server details" }),
  });
  await expect.poll(() => completed).toBe(true);
  const notifications = await inspector.evaluate(async () => {
    const registration = await navigator.serviceWorker.ready;
    return (await registration.getNotifications()).map(
      ({ tag, title, body }) => ({ tag, title, body }),
    );
  });
  expect(notifications).toEqual([
    {
      tag: "campfire-notification-41",
      title: "Campfire",
      body: expect.not.stringContaining("private server details"),
    },
  ]);
});
