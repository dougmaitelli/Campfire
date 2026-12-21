import type { PluginPage } from "../api/pluginPages";

export function pluginPagePath(page: PluginPage) {
  const pluginID = encodeURIComponent(page.plugin_id);
  const pageID = encodeURIComponent(page.id);
  return page.location === "sidebar"
    ? `extension/${pluginID}/${pageID}`
    : `plugin:${pluginID}:${pageID}`;
}
