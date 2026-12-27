import defaults from "./default.json";

// Only discovered IDs and catalog entries checked against them are valid bases.
declare const baseTheme: unique symbol;
export type BaseTheme = string & { readonly [baseTheme]: true };

interface BuiltIn {
  id: BaseTheme;
  name: string;
  href: string;
  background: string;
}

// Vite publishes metadata only; each palette stays in its own CSS asset.
declare const __BUILTIN_THEMES__: readonly BuiltIn[];
export const builtIns = __BUILTIN_THEMES__;
// The build rejects a configured ID that has no matching manifest.
export const defaultBuiltIn = builtIns.find(
  ({ id }) => id === defaults.defaultTheme,
)!;
export const defaultTheme = defaultBuiltIn.id;
