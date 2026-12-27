import { validThemeToken } from "./appearance";
import { readJSONArray } from "../api/client";
import { builtIns, type BaseTheme } from "./builtins";

export type ThemeKey = BaseTheme | `${string}.json`;

export interface InstalledTheme {
  file: `${string}.json`;
  name: string;
  base: BaseTheme;
  tokens: Record<string, string>;
}
type ThemeManifest = Omit<InstalledTheme, "base"> & {
  version: number;
  base: string;
};

function safeTheme(
  theme: ThemeManifest,
): theme is InstalledTheme & { version: number } {
  return (
    theme.version === 1 &&
    !!theme.name &&
    builtIns.some(({ id }) => id === theme.base) &&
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
