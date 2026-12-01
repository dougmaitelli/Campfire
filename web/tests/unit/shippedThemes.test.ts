import { readFileSync, readdirSync } from "node:fs";
import { expect, test } from "vitest";
import { builtIns } from "../../src/themes/catalog";

interface Manifest {
  version: number;
  base: string;
  tokens: Record<string, string>;
}
function manifests(dir: string) {
  return Object.fromEntries(
    readdirSync(dir)
      .filter((name) => name.endsWith(".json"))
      .map((name) => [
        name.slice(0, -5),
        JSON.parse(readFileSync(`${dir}/${name}`, "utf8")) as Manifest,
      ]),
  ) as Record<string, Manifest>;
}
const bases = manifests("src/themes/builtins");
const examples = manifests("../config/themes");
test("every picker base has a version 1 manifest and all sixteen terminal colors", () => {
  expect(Object.keys(bases).sort()).toEqual([...builtIns].sort());
  for (const [id, m] of Object.entries(bases)) {
    expect(m.base).toBe(id);
    expect(m.version).toBe(1);
    expect(
      Object.keys(m.tokens).filter((k) => k.startsWith("ansi-")),
    ).toHaveLength(16);
  }
});
function luminance(hex: string) {
  expect(hex).toMatch(/^#[\da-f]{6}$/i);
  const linear = (offset: number) => {
    const s = parseInt(hex.slice(offset, offset + 2), 16) / 255;
    return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * linear(1) + 0.7152 * linear(3) + 0.0722 * linear(5);
}
test.each(Object.entries({ ...bases, ...examples }))(
  "%s has legible text, action and status palette pairs after inheritance",
  (_, m) => {
    const t = {
      ...bases.campfire!.tokens,
      ...bases[m.base]!.tokens,
      ...m.tokens,
    };
    const pairs = [
      ...["bg", "surface", "control-bg", "sidebar-bg"].flatMap((bg) =>
        ["text", "muted"].map((fg) => [fg, bg]),
      ),
      ...["danger", "success", "warning", "attention", "critical"].map((fg) => [
        fg,
        `${fg}-surface`,
      ]),
      ...["accent", "secondary", "danger-accent"].map((bg) => [
        t["on-fill"] ? "on-fill" : "bg",
        bg,
      ]),
    ];
    for (const [fg, bg] of pairs) {
      const a = luminance(t[fg!]!),
        b = luminance(t[bg!]!);
      expect(
        (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05),
        `${fg} on ${bg}`,
      ).toBeGreaterThanOrEqual(4.5);
    }
  },
);
