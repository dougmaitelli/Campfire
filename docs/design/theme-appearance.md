# Theme appearance implementation notes

For installation and the supported JSON fields, see [installed panel themes](/Campfire/configuration/#installed-panel-themes). The six built-in manifests live in `web/src/themes/builtins/`; they pass through the same compiler at development time, rather than depending on a catalog request. Appearance is optional in the existing **version 1** format. The complete, loadable examples are `config/themes/graphite-grid.json` and `config/themes/soft-paper.json`.

## Path from manifest to component

1. `backend/internal/campfire/themes/directory.go` loads bounded regular files. `Catalog.Register` validates the base and palette; `appearance.go` validates only known roles, components and properties, and compiles them into canonical values. It merges individual control leaves into button leaves before applying button overrides. No selector comes from the manifest.
2. The existing public catalog returns the same entry shape (`file`, `name`, `base`, `version`, `tokens`). Styles are normalized once, before publication, not on every browser render. `web/src/themes/appearance.ts` checks the normalized property/value pairs at the browser boundary. `theme.ts` continues to remove old overrides, apply the selected base and set root properties. Portaled menus inherit from the same root.
3. CSS consumers apply the appropriate role and preserve their own state and accessibility rules. Button fills are tinted for semantic variants instead of overwriting their intent colors; focus is not a decorative shadow. The reduced-motion media queries gate movement and transitions. A terminal theme change updates xterm's font and refits using the existing subscription in `LogTerminal.tsx`.

| Role            | Consumers                                                          | Intentional exclusions                                                                                                      |
| --------------- | ------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------- |
| Control         | Text input, textarea, select trigger; default source for buttons   | A hover lift or button press must not move a text field. Selection indicators and switch travel remain functional geometry. |
| Button override | Button, link styled as a button, file-selector button              | Does not restyle unrelated native elements or turn a menu item into a raised button.                                        |
| Panel           | Content panel, drawer, dialog, resource graph, public status entry | Does not override fixed positioning, clipping, backdrops or status history.                                                 |
| Popup           | Select menu, action menu, account menu                             | Does not move a popup or suppress keyboard-selection feedback.                                                              |
| Fonts           | Body, headings, code views and xterm                               | Local font stacks only, no network assets. Preserve the monospace fallback for code and terminal.                           |

The existing sidebar background and navigation tokens still style navigation. Rows, selection marks and radios do not acquire arbitrary control geometry. Extend the schema only when there is a consumer and a theme that needs it.
