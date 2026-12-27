import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import manifest from "../../manifest.json";

test("installation has stable same-origin identity and starts at the panel, not a private deep link", () => {
  expect(manifest.id).toBe("/");
  expect(manifest.start_url).toBe("/");
  expect(manifest.scope).toBe("/");
  expect(manifest.display).toBe("standalone");
  expect(manifest.name).toBe("Campfire");
  expect(manifest.short_name).toBe("Campfire");
});

test("manifest icons exist at their advertised PNG sizes, with a separate maskable icon", () => {
  expect(
    manifest.icons.map(({ sizes, purpose }) => `${sizes}:${purpose}`),
  ).toEqual(["192x192:any", "512x512:any", "512x512:maskable"]);
  for (const icon of manifest.icons) {
    expect(icon.src).toMatch(/^\/icons\/[a-z0-9-]+\.png$/);
    expect(icon.type).toBe("image/png");
    const png = readFileSync(`public${icon.src}`);
    expect(png.subarray(1, 4).toString()).toBe("PNG");
    expect(`${png.readUInt32BE(16)}x${png.readUInt32BE(20)}`).toBe(icon.sizes);
  }
});

test("entrypoint links the manifest and a real Apple touch icon", () => {
  const html = readFileSync("index.html", "utf8");
  const document = new DOMParser().parseFromString(html, "text/html");
  expect(
    document.querySelector('link[rel="manifest"]')?.getAttribute("href"),
  ).toBe("/manifest.webmanifest");
  const icon = document.querySelector('link[rel="apple-touch-icon"]');
  expect(icon?.getAttribute("href")).toBe("/icons/apple-touch-icon.png");
  const png = readFileSync("public/icons/apple-touch-icon.png");
  expect(png.readUInt32BE(16)).toBe(180);
  expect(png.readUInt32BE(20)).toBe(180);
});
