import type { Page } from "@playwright/test";
import { test, expect, pageFixture } from "./fixtures";
import { login } from "./screens";
import { jobFixture } from "./jobFixtures";
import { JobStatus, JobStep } from "../web/src/contracts/domains";

test("page sizes reset the page, replace rows, preserve filters and history, and poll only the selected size", async ({
  page,
}) => {
  await page.clock.install();
  await login(page);
  const jobs = Array.from({ length: 65 }, (_, index) =>
    jobFixture({
      id: `sized-job-${index}`,
      status: JobStatus.Completed,
      step: JobStep.Cleanup,
      can_cancel: false,
      finished_at: 1792670400,
    }),
  );
  const requests: URLSearchParams[] = [];
  await page.route("**/api/v1/jobs?*", (route) => {
    const query = new URL(route.request().url()).searchParams;
    requests.push(query);
    const number = Number(query.get("page") ?? 1);
    const size = Number(query.get("page_size") ?? 20);
    return route.fulfill({
      json: pageFixture(
        jobs.slice((number - 1) * size, number * size),
        number,
        jobs.length,
        size,
      ),
    });
  });
  await page.goto("/#jobs?status=completed&page=2");
  const list = page.getByRole("region", { name: "Jobs", exact: true });
  const size = list.getByRole("combobox", {
    name: "Show rows per page",
    exact: true,
  });
  const rows = list.locator("tbody tr");
  await expect(rows).toHaveCount(20);
  await expect(list.getByRole("status")).toHaveText("21–40 of 65");
  await size.click();
  await page.getByRole("option", { name: "50", exact: true }).click();
  await expect(rows).toHaveCount(50);
  await expect(page).toHaveURL(/#jobs\?status=completed&page_size=50$/);
  requests.length = 0;
  await page.clock.runFor(35000);
  await expect.poll(() => requests.length).toBeGreaterThan(0);
  expect(
    requests.every(
      (query) =>
        query.get("page_size") === "50" &&
        query.get("page") === "1" &&
        query.get("status") === "completed",
    ),
  ).toBe(true);
  await list.getByRole("button", { name: "Next", exact: true }).click();
  await expect(rows).toHaveCount(15);
  await expect(list.getByRole("status")).toHaveText("51–65 of 65");
  await size.click();
  await page.getByRole("option", { name: "100", exact: true }).click();
  await expect(rows).toHaveCount(65);
  await expect(size).toHaveText("100");
  await page.goBack();
  await expect(rows).toHaveCount(15);
  await expect(size).toHaveText("50");
  await page.goForward();
  await expect(rows).toHaveCount(65);
  await expect(size).toHaveText("100");
  await size.click();
  await page.getByRole("option", { name: "20", exact: true }).click();
  await expect(rows).toHaveCount(20);
  await expect(page).toHaveURL(/#jobs\?status=completed$/);
});

async function openLargeHistory(page: Page) {
  await login(page);
  await page.setViewportSize({ width: 320, height: 800 });
  await page.route("**/api/v1/jobs?*", (route) => {
    const query = new URL(route.request().url()).searchParams;
    return route.fulfill({
      json: pageFixture([jobFixture()], Number(query.get("page")), 2040),
    });
  });
  await page.goto("/#jobs?page=35");
  const nav = page.getByRole("navigation", { name: "Pagination" });
  const input = nav.getByRole("textbox", { name: "Go to page" });
  await expect(input).toHaveValue("35");
  return { nav, input };
}

test.describe("touch pagination", () => {
  test.use({ hasTouch: true, isMobile: true });

  test("page jumps can be confirmed without a return key", async ({ page }) => {
    const { nav, input } = await openLargeHistory(page);
    const confirm = nav.getByRole("button", { name: "Confirm page number" });
    await expect(confirm).toBeHidden();
    await input.tap();
    await input.fill("103");
    await confirm.tap();
    await expect(input).toHaveValue("103");
    await expect(input).toBeFocused();
    await input.fill("47");
    await confirm.tap();
    await expect(nav.getByRole("status")).toHaveText("921–940 of 2040");
    await expect(confirm).toBeHidden();
    await input.fill("25");
    await nav.getByRole("button", { name: "Next" }).tap();
    await expect(input).toHaveValue("48");
    await page.goBack();
    await expect(input).toHaveValue("47");
  });
});

test("large histories support validated keyboard jumps from the current page on mobile", async ({
  page,
}) => {
  const { nav, input } = await openLargeHistory(page);
  await input.fill("103");
  await input.press("Enter");
  await expect(input).toBeFocused();
  await expect(page).toHaveURL(/#jobs\?page=35$/);
  await input.press("Escape");
  await expect(input).toHaveValue("35");
  await input.fill("102");
  await input.press("Enter");
  await expect(nav.getByRole("status")).toHaveText("2021–2040 of 2040");
  await expect(nav.getByRole("button", { name: "Next" })).toBeDisabled();
});
