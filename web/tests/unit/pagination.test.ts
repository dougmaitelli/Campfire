import { expect, test, vi } from "vitest";
import { validPageBounds, pageQuery, readPage } from "../../src/api/pagination";
import { pageFixture } from "../pageFixture";

test("the shared reader checks numbered-page bounds", () => {
  expect(validPageBounds(pageFixture(["one"]))).toBe(true);
  expect(validPageBounds(pageFixture([], 3, 0))).toBe(true);
  for (const changes of [
    { page: 0 },
    { page: 1.5 },
    { page_size: 0 },
    { page_size: 101 },
    { total_items: -1 },
    { total_items: 1.5 },
    { total_pages: 2 },
    { total_pages: Infinity },
  ]) {
    const value = pageFixture(["one"]);
    expect(
      validPageBounds({
        ...value,
        pagination: { ...value.pagination, ...changes },
      }),
    ).toBe(false);
  }
  expect(validPageBounds(pageFixture(["one", "two"], 1, 2, 1))).toBe(false);
});

test.each([
  null,
  { ...pageFixture([]), items: "x" },
  { ...pageFixture([]), items: { length: 0 } },
  { items: [] },
  { pagination: pageFixture([]).pagination },
])("rejects an invalid page envelope before rendering: %j", async (body) => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(Response.json(body));
  await expect(
    readPage("/api/v1/audit", new AbortController().signal),
  ).rejects.toThrow();
});

test("all numbered history requests use the same size and query names", () => {
  expect(pageQuery(3).toString()).toBe("page=3&page_size=20");
  expect(pageQuery(2, 100).toString()).toBe("page=2&page_size=100");
});
