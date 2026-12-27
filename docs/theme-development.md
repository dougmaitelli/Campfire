---
title: Theme development
description: Create a version 1 JSON theme by customizing a built-in palette, fonts, and controls.
---

Start with a built-in theme and override only what you want to change. The panel publishes installed themes before sign-in, so **never include secrets**. After saving the JSON, follow [Install a panel theme](/Campfire/configuration/#installed-panel-themes) to try it in your browser.

## Colors and sizing

Save this example as [`northern-lights.json`](https://github.com/dougmaitelli/Campfire/blob/master/config/themes/northern-lights.json):

```json
{
  "version": 1,
  "name": "Northern Lights",
  "base": "fjord",
  "tokens": {
    "bg": "#102622",
    "sidebar-background": "linear-gradient(135deg, #294849, #142332)",
    "accent": "#82e8ac",
    "border": "#406757",
    "corner-unit": "1.2px",
    "ansi-green": "#84e6a5"
  }
}
```

For `base`, use the filename of any [built-in theme](https://github.com/dougmaitelli/Campfire/tree/master/backend/internal/campfire/themes/builtins) without `.json`. If your theme used `campfire` or `legacy`, switch to a supported base such as `cinder` and check the colors you inherit. The panel skips themes with an unknown base.

Omitted tokens inherit from that base, including its light or dark color scheme. Keys omit the leading `--`. See `tokens` in the built-in files for palette, shadow, and terminal color names. Use `text` and `muted` for labels, `surface` and `control-bg` for their backgrounds, and `on-fill` for text on filled actions. When changing a status, check its text, border, and surface together (for example `danger`, `danger-border`, and `danger-surface`). Colors take `#RRGGBB` or `#RRGGBBAA`. Each of the 16 ANSI colors can be set independently of console text and background. For sizing, `corner-unit` and `border-width` accept `0px` through `4px`. `focus-width` accepts `2px` through `4px` to preserve the keyboard focus indicator. These values allow up to two decimal places.

`sidebar-background` replaces the full sidebar surface, including its default grain and glow, without changing active navigation items. `button-background` sets the shared surface for buttons, including file-picker buttons. Ordinary buttons show it directly. Colored variants and hover, selected, and disabled states tint the same surface with their palette colors so, for example, a destructive action stays recognizable. A solid color stays solid; a gradient keeps its pattern. Focus rings, borders, and press feedback remain independent. Omit the token to keep the base theme’s original button styling.

Both background tokens accept a hex color or a two-color gradient. For example: `linear-gradient(135deg, #82e8ac30, #10262200)` or `radial-gradient(ellipse at top left, #82e8ac30, #10262200)`. Linear angles are whole degrees from 0 to 359; radial positions are `top left`, `top right`, `bottom left`, or `bottom right`. Arbitrary CSS, URLs, downloadable fonts, and scripts are not supported. To choose a local font, use `appearance.fonts` below. Test contrast in the panel and terminal before publishing.

## Appearance roles (version 1)

Keep `"version": 1` and the `tokens` object (it can be `{}`). Optionally add an `appearance` object alongside `tokens`. Start with the closest base and specify only the differences. Unknown tokens or appearance properties invalidate the file. Do not copy normalized `appearance-*` properties from the public API into `tokens`; use the role and component keys below. [`graphite-grid.json`](https://github.com/dougmaitelli/Campfire/blob/master/config/themes/graphite-grid.json) demonstrates square, shadowless controls; [`soft-paper.json`](https://github.com/dougmaitelli/Campfire/blob/master/config/themes/soft-paper.json) demonstrates rounded panels, serif headings and raised buttons. To try either example, copy its JSON file into the mounted directory. There is no need to install the six built-in manifests.

```json
{
  "version": 1,
  "name": "Notebook",
  "base": "parchment",
  "tokens": {},
  "appearance": {
    "fonts": { "heading": ["Georgia", "serif"], "headingWeight": 600 },
    "roles": {
      "control": { "radius": 4, "border": { "width": 1, "style": "solid" } },
      "popup": { "radius": 6 }
    },
    "components": {
      "button": {
        "hover": { "translateY": -1 },
        "pressed": { "shadow": "none" }
      }
    }
  }
}
```

- `roles.control` styles text inputs, textareas, select triggers and buttons; `roles.panel` styles content panels, drawers, dialogs, resource graphs and public status cards; `roles.popup` styles select, action and account menus. `components.button` overrides inherited control properties for buttons, including file-picker buttons. A partial border or state override replaces just the supplied properties, not its siblings.
- For ordinary buttons, the most specific background wins: `components.button.background`, then `roles.control.background`, then `tokens.button-background`, then the base styling. Semantic tints and focus indicators are applied by the panel.
- Each role accepts `background` (the color or gradient format above), `border` (`style`: `none`, `solid`, `dashed` or `dotted`; `width`: 0–4; `color`: hex), `radius` (0–24), and `shadow`. Geometry uses whole CSS pixels. A shadow is `"none"` or a list of one or two layers, each with `x`/`y` (−24 to 24), `blur` (0–48), `spread` (−8 to 8), `color` (hex), and optional boolean `inset`. Lists replace inherited lists.
- Controls and buttons also accept `durationMs` (0–250) and `hover` / `pressed` objects with `background`, `borderColor`, `shadow` and `translateY` (−2 to 2). Press and translation are action-button effects; text fields stay still. Disabled buttons don't take interaction styles. The pressed state takes precedence over hover, focus indications remain visible, and reduced-motion mode suppresses movement and transitions.
- `fonts` accepts `body`, `heading`, `monospace` and `headingWeight` (400–800 in steps of 100). Each stack contains 1–4 local family names, each up to 48 ASCII letters, digits, spaces or hyphens starting with a letter. End with `serif`, `sans-serif`, `system-ui`, `monospace`, `ui-serif`, `ui-sans-serif` or `ui-monospace`; the shared code and terminal stack must end with `monospace`. Fonts are not downloaded.
