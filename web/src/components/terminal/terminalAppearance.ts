import type { ITheme } from "@xterm/xterm";
import type { ISearchOptions } from "@xterm/addon-search";

// xterm draws its own palette; pass resolved values rather than CSS var() strings.
export function terminalAppearance() {
  const styles = getComputedStyle(document.documentElement);
  const token = (name: string) => styles.getPropertyValue(`--${name}`).trim();
  const theme: ITheme = {
    background: token("console-bg"),
    foreground: token("text"),
    selectionBackground: token("console-selection"),
    black: token("ansi-black"),
    red: token("ansi-red"),
    green: token("ansi-green"),
    yellow: token("ansi-yellow"),
    blue: token("ansi-blue"),
    magenta: token("ansi-magenta"),
    cyan: token("ansi-cyan"),
    white: token("ansi-white"),
    brightBlack: token("ansi-bright-black"),
    brightRed: token("ansi-bright-red"),
    brightGreen: token("ansi-bright-green"),
    brightYellow: token("ansi-bright-yellow"),
    brightBlue: token("ansi-bright-blue"),
    brightMagenta: token("ansi-bright-magenta"),
    brightCyan: token("ansi-bright-cyan"),
    brightWhite: token("ansi-bright-white"),
  };
  const decorations: ISearchOptions["decorations"] = {
    matchBackground: token("accent-subtle"),
    matchOverviewRuler: token("accent"),
    activeMatchBackground: token("accent-border"),
    activeMatchBorder: token("accent"),
    activeMatchColorOverviewRuler: token("accent"),
  };
  return { theme, decorations, fontFamily: token("font-terminal") };
}
