import { apiFetch, readJSON, readJSONArray } from "./client";
import { serverPluginsURL } from "./plugins";

export interface PluginPage {
  plugin_id: string;
  plugin_name: string;
  revision: string;
  id: string;
  name: string;
  location: "sidebar" | "server";
}

const sidebarPages = "/api/v1/plugin-pages";

export async function listPluginPages(
  serverID: string | undefined,
  signal: AbortSignal,
) {
  const url = serverID ? `${serverPluginsURL(serverID)}/pages` : sidebarPages;
  return readJSONArray<PluginPage>(await apiFetch(url, { signal }));
}

export function pluginPageURL(page: PluginPage, serverID?: string) {
  const plugin = encodeURIComponent(page.plugin_id);
  const id = encodeURIComponent(page.id);
  return serverID
    ? `${serverPluginsURL(serverID)}/${plugin}/pages/${id}`
    : `${sidebarPages}/${plugin}/${id}`;
}

export async function getPluginDocument(
  url: string,
  revision: string,
  signal: AbortSignal,
) {
  const response = await apiFetch(url, {
    signal,
    headers: { "X-Plugin-Revision": revision },
  });
  return (await readJSON<{ html: string }>(response)).html;
}

export async function getPluginPageServer(
  page: PluginPage,
  serverID: string,
  signal: AbortSignal,
) {
  return readJSON<unknown>(
    await apiFetch(`${pluginPageURL(page, serverID)}/context`, {
      signal,
      headers: { "X-Plugin-Revision": page.revision },
    }),
  );
}
