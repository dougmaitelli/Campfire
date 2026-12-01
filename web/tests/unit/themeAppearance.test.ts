import { readFileSync } from "node:fs";
import { expect, test } from "vitest";
import { validThemeToken } from "../../src/themes/appearance";

test("the browser accepts the complete normalized registration fixture", () => {
  const fixture = JSON.parse(
    readFileSync(
      "../backend/internal/campfire/themes/testdata/appearance.json",
      "utf8",
    ),
  ) as { expected: Record<string, string> };
  for (const [key, value] of Object.entries(fixture.expected))
    expect(validThemeToken(key, value), key).toBe(true);
});

test.each([
  ["appearance-button-shadow", "0px 0px 100px 0px #abcdef"],
  ["appearance-popup-shadow", "url(/resource)"],
  ["appearance-button-hover-offset", "3px"],
  ["appearance-panel-duration", "1ms"],
  ["appearance-panel-radius", "25px"],
  ["appearance-button-hover-border-style", "solid"],
  ["appearance-control-border-style", "hidden"],
  ["font-body", "url(/font), serif"],
  ["font-terminal", '"Consolas", sans-serif'],
  ["focus-width", "0px"],
  ["heading-weight", "450"],
  ["layout", "0px"],
])("rejects invalid normalized property %s", (key, value) =>
  expect(validThemeToken(key, value)).toBe(false),
);
