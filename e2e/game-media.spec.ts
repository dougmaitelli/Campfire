import { test, expect } from "./fixtures";
import type { Page as Paginated } from "../web/src/api/pagination";
import type { GameEvent } from "../web/src/api/gameEvents";
import { loginWithApi } from "./auth";

test("game activity loads protected screenshots and playable clips", async ({
  page,
}) => {
  await loginWithApi(page.request);
  await page.goto("/#servers/survival/activity");
  await page
    .getByRole("button", { name: "Alex earned Stone Age", exact: true })
    .click();
  const image = page.getByRole("img", { name: "mock-world.png" });
  await expect(image).toBeVisible();
  await image.evaluate((element) => (element as HTMLImageElement).decode());
  const video = page.getByLabel("mock-clip.webm", { exact: true });
  await expect(video).toBeVisible();
  await video.evaluate(async (element) => {
    const clip = element as HTMLVideoElement;
    clip.load();
    await clip.play();
    clip.pause();
  });
  expect(
    await video.evaluate((element) => (element as HTMLVideoElement).duration),
  ).toBeGreaterThan(0);
  const source = await video.locator("source").getAttribute("src");
  if (!source) throw new Error("Missing clip URL");
  const range = await page.request.get(source, {
    headers: { Range: "bytes=0-15" },
  });
  expect(range.status()).toBe(206);
  expect((await range.body()).length).toBe(16);
  const download = await page.request.get(`${source}?download=1`);
  expect(download.headers()["content-disposition"]).toContain("attachment");
  expect(download.headers()["cache-control"]).toContain("no-store");
});

test("game media cannot be downloaded without server access", async ({
  page,
}) => {
  await loginWithApi(page.request);
  const response = await page.request.get("/api/v1/servers/survival/events");
  const events = (await response.json()) as Paginated<GameEvent>;
  const event = events.items.find((item) => item.attachments?.length);
  if (!event) throw new Error("Missing media fixture");
  const url = `/api/v1/servers/survival/events/${event.id}/media/screenshot`;
  const anonymous = await page.request.get(url, { headers: { Cookie: "" } });
  expect(anonymous.status()).toBe(401);
  await page.context().clearCookies();
  await loginWithApi(page.request, "viewer");
  expect((await page.request.get(url)).status()).toBe(404);
});
