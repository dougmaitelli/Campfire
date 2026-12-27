import { readdirSync, readFileSync } from "node:fs";
import defaults from "../web/src/themes/default.json" with { type: "json" };
import graphiteGrid from "../config/themes/graphite-grid.json" with { type: "json" };
import northernLights from "../config/themes/northern-lights.json" with { type: "json" };
import softPaper from "../config/themes/soft-paper.json" with { type: "json" };

const dir = new URL(
  "../backend/internal/campfire/themes/builtins/",
  import.meta.url,
);
export const names = Object.fromEntries(
  readdirSync(dir)
    .filter((file) => file.endsWith(".json"))
    .sort()
    .map((file) => {
      const manifest: { name: string } = JSON.parse(
        readFileSync(new URL(file, dir), "utf8"),
      );
      return [file.slice(0, -5), manifest.name] as const;
    }),
);

export const defaultTheme = defaults.defaultTheme;
export const defaultLabel = `${names[defaultTheme]} (default)`;

// Fixtures for scenarios that depend on a particular palette or appearance.
export const Emerald = "emerald";
export const Fjord = "fjord";
export const Mocha = "mocha";
export const Parchment = "parchment";
export const Porcelain = "porcelain";
export const northernLightsBase = northernLights.base;
export const installed = {
  graphiteGrid: graphiteGrid.name,
  northernLights: northernLights.name,
  softPaper: softPaper.name,
};
