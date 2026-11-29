import { isRecord } from "../utils/validation";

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
function isInstalled(value: unknown): value is InstalledTheme {
  return (
    isRecord(value) &&
    value.version === 1 &&
    typeof value.file === "string" &&
    value.file.endsWith(".json") &&
    !/[\\/]/.test(value.file) &&
    typeof value.name === "string" &&
    builtIns.some((base) => base === value.base) &&
    isRecord(value.tokens) &&
    Object.entries(value.tokens).every(
      ([key, v]) =>
        /^[a-z][a-z-]*$/.test(key) &&
        typeof v === "string" &&
        (/^(?:#[a-f\d]{6}|#[a-f\d]{8})$/i.test(v) ||
          /^[0-4](?:\.\d{1,2})?px$/.test(v)),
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
  const data: unknown = await response.json();
  if (!Array.isArray(data) || data.length > 128 || !data.every(isInstalled))
    throw new Error("Invalid theme catalog");
  return data;
}
