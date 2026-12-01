// The catalog compiles the manifest once, into bounded, canonical CSS values.
// Check those values again before installing them on the document root.
const hex = "#(?:[A-Fa-f0-9]{6}|[A-Fa-f0-9]{8})";
const color = new RegExp(`^${hex}$`);
const gradient = new RegExp(
  `^(?:linear-gradient\\((?:0|[1-9][0-9]?|[12][0-9]{2}|3[0-5][0-9])deg|radial-gradient\\(ellipse at (?:top|bottom) (?:left|right)), *${hex}, *${hex}\\)$`,
);
const palette = new Set(
  "bg console-bg console-selection sidebar-bg surface border border-strong text muted accent secondary surface-hover accent-subtle accent-border accent-hover control-bg ember-glow surface-highlight control-highlight control-shade control-rim danger-accent warning-accent danger danger-border danger-surface success success-border success-surface pending warning warning-border warning-surface attention attention-border attention-surface critical critical-border critical-surface error hover-mix on-fill sidebar-shadow disabled-shade button-shade button-shadow inset-shadow card-shadow pressed-shadow control-shadow panel-shadow switch-shadow icon-shadow icon-highlight disabled-highlight popover-shadow dialog-shadow backdrop".split(
    " ",
  ),
);
const ansi =
  /^ansi-(?:bright-)?(?:black|red|green|yellow|blue|magenta|cyan|white)$/;
const generics = new Set([
  "serif",
  "sans-serif",
  "monospace",
  "system-ui",
  "ui-serif",
  "ui-sans-serif",
  "ui-monospace",
]);
const background = (v: string) => color.test(v) || gradient.test(v);
function integer(v: string, unit: string, min: number, max: number) {
  if (!v.endsWith(unit)) return false;
  const n = v.slice(0, -unit.length);
  return /^-?\d+$/.test(n) && Number(n) >= min && Number(n) <= max;
}
function shadow(v: string) {
  if (v === "none") return true;
  const layers = v.split(", ");
  return (
    layers.length <= 2 &&
    layers.every((layer) => {
      const parts = layer.replace(/^inset /, "").split(" ");
      return (
        parts.length === 5 &&
        integer(parts[0]!, "px", -24, 24) &&
        integer(parts[1]!, "px", -24, 24) &&
        integer(parts[2]!, "px", 0, 48) &&
        integer(parts[3]!, "px", -8, 8) &&
        color.test(parts[4]!)
      );
    })
  );
}
export function validThemeToken(key: string, v: unknown): boolean {
  if (typeof v !== "string" || v.length > 256 || /[\r\n]/.test(v)) return false;
  if (palette.has(key) || ansi.test(key)) return color.test(v);
  if (key === "sidebar-background" || key === "button-background")
    return background(v);
  if (key === "corner-unit" || key === "border-width" || key === "focus-width")
    return (
      /^(?:[0-3](?:\.\d{1,2})?|4(?:\.0{1,2})?)px$/.test(v) &&
      (key !== "focus-width" || parseFloat(v) >= 2)
    );
  if (key === "heading-weight") return /^[4-8]00$/.test(v);
  if (
    ["font-body", "font-heading", "font-code", "font-terminal"].includes(key)
  ) {
    const names = v.split(", ");
    const last = names.at(-1)!;
    return (
      names.length <= 4 &&
      generics.has(last) &&
      (!["font-code", "font-terminal"].includes(key) || last === "monospace") &&
      names.every(
        (n) => generics.has(n) || /^"[A-Za-z][A-Za-z0-9 -]{0,47}"$/.test(n),
      )
    );
  }
  const match =
    /^appearance-(control|button|panel|popup)-(?:(hover|pressed)-)?(.+)$/.exec(
      key,
    );
  if (!match) return false;
  const [, role, state, property] = match;
  const interactive = role === "button" || role === "control";
  if (
    state &&
    (!interactive ||
      !["offset", "shadow", "background", "border-color"].includes(property!))
  )
    return false;
  switch (property) {
    case "offset":
      return !!state && integer(v, "px", -2, 2);
    case "duration":
      return interactive && integer(v, "ms", 0, 250);
    case "border-style":
      return ["solid", "dashed", "dotted", "none"].includes(v);
    case "background":
      return background(v);
    case "border-color":
      return color.test(v);
    case "border-width":
      return integer(v, "px", 0, 4);
    case "radius":
      return integer(v, "px", 0, 24);
    case "shadow":
      return shadow(v);
    default:
      return false;
  }
}
