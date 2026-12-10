import { validThemeToken } from "./appearance";
import { readJSONArray } from "../api/client";

export const builtIns = [
  "campfire",
  "parchment",
  "fjord",
  "mocha",
  "emerald",
  "porcelain",
] as const;
export type BaseTheme = (typeof builtIns)[number];
export type ThemeKey = BaseTheme | `${string}.json`;
export interface InstalledTheme {
  file: `${string}.json`;
  name: string;
  base: BaseTheme;
  tokens: Record<string, string>;
}
type ThemeManifest = InstalledTheme & { version: number };

function safeTheme(theme: ThemeManifest): boolean {
  return (
    theme.version === 1 &&
    !!theme.name &&
    builtIns.includes(theme.base) &&
    theme.file.endsWith(".json") &&
    !/[\\/]/.test(theme.file) &&
    Object.entries(theme.tokens).every(([key, token]) =>
      validThemeToken(key, token),
    )
  );
}
export async function readThemeCatalog(
  signal: AbortSignal,
): Promise<InstalledTheme[]> {
  const response = await fetch("/api/v1/public/themes", {
    signal,
    credentials: "omit",
  });
  if (!response.ok) throw new Error("Theme catalog unavailable");
  const themes = await readJSONArray<ThemeManifest>(response, 128);
  if (!themes.every(safeTheme)) throw new Error("Invalid theme catalog");
  return themes;
}
