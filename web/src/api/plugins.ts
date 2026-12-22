import {
  API_READ_TIMEOUT_MS,
  apiDelete,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";
import { RequestTimeout } from "../config/policies";
import i18n from "../i18n";
import type { ServerAction } from "../contracts/domains";
import type { ServerIntegrationInput } from "./integrations";
import { pageQuery, readPage } from "./pagination";
import { listServers } from "./servers";

export type PluginPermission =
  | "events.power"
  | "events.backups"
  | "events.game"
  | "events.alerts"
  | "servers.read"
  | "servers.metrics"
  | "servers.game_state"
  | "servers.settings"
  | "servers.power"
  | "servers.backup"
  | "notifications.send"
  | "ui.pages"
  | "storage"
  | "http";

export interface PluginSetting {
  key: string;
  type: "string" | "integer" | "boolean" | "secret";
  label?: string;
  description?: string;
  required?: boolean;
}

export interface PluginActionSummary {
  id: string;
  name: string;
  description?: string;
}

export interface ServerPluginActions {
  plugin_id: string;
  plugin_name: string;
  revision: string;
  actions: PluginActionSummary[];
}

export interface PluginAction extends PluginActionSummary {
  triggers: ("schedule" | "manual" | "webhook")[];
  suggested_cron?: string;
}

export interface PluginActionOptions {
  plugin_id: string;
  plugin_name: string;
  plugin_digest: string;
  actions: PluginAction[];
}

export interface PluginManifestPage {
  id: string;
  name: string;
  location: "sidebar" | "server";
  entry: string;
}

export interface PluginManifest {
  schema: number;
  id: string;
  name: string;
  version: string;
  description: string;
  author: string;
  update_url?: string;
  api_version: number;
  permissions: PluginPermission[] | null;
  actions?: PluginAction[] | null;
  pages?: PluginManifestPage[] | null;
  network?: { hosts?: string[] | null };
  settings?: PluginSetting[] | null;
  subscriptions?: ServerIntegrationInput["subscriptions"] | null;
}

interface PluginStatus {
  revision: string;
  state: "installed" | "enabled" | "disabled" | "faulted";
  error?: string | undefined;
  failures: number;
  updated_at: number;
}

export interface PluginSummary extends PluginStatus {
  id: string;
  name: string;
  version: string;
  server_count: number;
  has_update_url: boolean;
}

export interface PluginPreview {
  file: Blob;
  manifest: PluginManifest;
}

export interface PluginUpdate {
  id: string;
  revision: string;
  automatic: boolean;
  checked_at: number;
  available: boolean;
  version?: string;
  digest?: string;
  error?: string;
}

export interface Plugin extends PluginStatus {
  manifest: PluginManifest;
  digest: string;
  previous_manifest?: PluginManifest;
  settings: Record<string, string> | null;
  configured_secrets?: string[] | null;
  server_ids?: string[] | null;
}

export interface PluginRun {
  revision: string;
  id: number;
  server_id: string;
  event_id: string;
  type: string;
  state:
    "pending" | "running" | "sending" | "delivered" | "failed" | "cancelled";
  attempts: number;
  can_retry: boolean;
  retry_blocked?: string;
  notice_outcome?: "created" | "duplicate" | "rate_limited";
  server_action?:
    | ServerAction.Start
    | ServerAction.Stop
    | ServerAction.Restart
    | ServerAction.Kill
    | ServerAction.Backup;
  server_action_outcome?: "accepted" | "cooldown" | "denied";
  operation_id?: string;
  operation_available?: boolean;
  error?: string;
  created_at: number;
  updated_at: number;
}

const base = "/api/v1/plugins";
const pluginURL = (id: string) => `${base}/${encodeURIComponent(id)}`;
export const serverPluginsURL = (id: string) =>
  `/api/v1/servers/${encodeURIComponent(id)}/plugins`;

export function pluginWebhookURL(
  id: string,
  actionID: string,
  serverID: string,
) {
  return `${window.location.origin}/api/v1/public/plugins/${encodeURIComponent(id)}/webhooks/${encodeURIComponent(actionID)}/${encodeURIComponent(serverID)}`;
}

function readSignal(signal: AbortSignal) {
  return AbortSignal.any([signal, AbortSignal.timeout(API_READ_TIMEOUT_MS)]);
}

export async function listPlugins(signal: AbortSignal) {
  return readJSONArray<PluginSummary>(
    await apiFetch(base, { signal: readSignal(signal) }),
  );
}

export async function getPlugin(id: string, signal: AbortSignal) {
  return readJSON<Plugin>(await apiFetch(pluginURL(id), { signal }));
}

export async function listServerPluginActions(
  serverID: string,
  signal: AbortSignal,
) {
  return readJSONArray<ServerPluginActions>(
    await apiFetch(`${serverPluginsURL(serverID)}/actions`, { signal }),
  );
}

export async function runServerPluginAction(
  serverID: string,
  plugin: ServerPluginActions,
  actionID: string,
) {
  await expectStatus(
    await apiFetch(
      `${serverPluginsURL(serverID)}/${encodeURIComponent(plugin.plugin_id)}/actions/${encodeURIComponent(actionID)}`,
      { method: "POST", headers: revisionHeaders(plugin) },
    ),
    202,
  );
}

export async function listScheduledPlugins(
  serverID: string,
  signal: AbortSignal,
) {
  const options = await readJSONArray<PluginActionOptions>(
    await apiFetch(
      `${base}/actions/options?server_id=${encodeURIComponent(serverID)}`,
      { signal },
    ),
  );
  return options.flatMap((plugin) => {
    const actions = plugin.actions.filter(({ triggers }) =>
      triggers.includes("schedule"),
    );
    return actions.length ? [{ ...plugin, actions }] : [];
  });
}

export async function runPluginAction(
  plugin: Plugin,
  actionID: string,
  serverID: string,
) {
  await expectStatus(
    await apiJSON(
      `${pluginURL(plugin.manifest.id)}/actions/${encodeURIComponent(actionID)}`,
      { server_id: serverID },
      { headers: revisionHeaders(plugin) },
    ),
    202,
  );
}

export async function listPluginServers(signal: AbortSignal) {
  const servers = await listServers(readSignal(signal));
  return servers.filter((server) => !server.deletion_pending);
}

function revisionHeaders({ revision }: { revision: string }) {
  return { "X-Plugin-Revision": revision };
}

export async function listPluginUpdates(signal: AbortSignal) {
  return readJSONArray<PluginUpdate>(
    await apiFetch(`${base}/updates`, { signal: readSignal(signal) }),
  );
}

export async function checkPluginUpdate(
  plugin: Pick<PluginUpdate, "id" | "revision">,
) {
  return readJSON<PluginUpdate>(
    await apiJSON(
      `${pluginURL(plugin.id)}/check-update`,
      {},
      { headers: revisionHeaders(plugin) },
    ),
  );
}

export async function setPluginUpdateChecks(
  update: PluginUpdate,
  automatic: boolean,
) {
  return readJSON<PluginUpdate>(
    await apiJSON(
      `${pluginURL(update.id)}/update-checks`,
      { automatic },
      { method: "PUT", headers: revisionHeaders(update) },
    ),
  );
}

export async function downloadPluginUpdate(
  update: PluginUpdate,
  digest: string,
) {
  const response = await expectStatus(
    await apiJSON(
      `${pluginURL(update.id)}/download-update`,
      { digest },
      {
        headers: { ...revisionHeaders(update), Accept: "application/zip" },
        signal: AbortSignal.timeout(RequestTimeout.PluginTransfer),
      },
    ),
    200,
  );
  if (response.headers.get("Content-Type")?.split(";")[0] !== "application/zip")
    throw new Error(i18n.t("plugins.downloadFailed"));
  try {
    return await response.blob();
  } catch (cause) {
    throw new Error(i18n.t("plugins.downloadFailed"), { cause });
  }
}

function upload(url: string, file: Blob, current?: Plugin) {
  return apiFetch(url, {
    method: current ? "PUT" : "POST",
    signal: AbortSignal.timeout(RequestTimeout.PluginTransfer),
    body: file,
    headers: {
      "Content-Type": "application/zip",
      ...(current && revisionHeaders(current)),
    },
  });
}

export async function previewPlugin(
  file: Blob,
  current?: PluginManifest,
): Promise<PluginPreview> {
  if (file.size > 16 * 1024 * 1024) throw new Error(i18n.t("plugins.tooLarge"));
  const manifest = await readJSON<PluginManifest>(
    await upload(`${base}/preview`, file),
  );
  if (current && manifest.id !== current.id)
    throw new Error(i18n.t("plugins.wrongID", { id: current.id }));
  if (
    current &&
    manifest.version.localeCompare(current.version, "en", {
      numeric: true,
    }) <= 0
  )
    throw new Error(i18n.t("plugins.notNewer", { version: current.version }));
  return { file, manifest };
}

export async function installPlugin(file: Blob) {
  return readJSON<Plugin>(await expectStatus(await upload(base, file), 201));
}

export async function updatePlugin(plugin: Plugin, file: Blob) {
  return readJSON<Plugin>(
    await upload(`${pluginURL(plugin.manifest.id)}/package`, file, plugin),
  );
}

export async function configurePlugin(
  plugin: Plugin,
  settings: Record<string, string>,
  serverIDs: string[],
) {
  return readJSON<Plugin>(
    await apiJSON(
      `${pluginURL(plugin.manifest.id)}/configuration`,
      {
        digest: plugin.digest,
        settings,
        server_ids: serverIDs,
      },
      { method: "PUT", headers: revisionHeaders(plugin) },
    ),
  );
}

export async function enablePlugin(plugin: Plugin) {
  const { manifest, digest } = plugin;
  return readJSON<Plugin>(
    await apiJSON(
      `${pluginURL(manifest.id)}/enable`,
      {
        digest,
        permissions: manifest.permissions ?? [],
        hosts: manifest.network?.hosts ?? [],
      },
      { headers: revisionHeaders(plugin) },
    ),
  );
}

export async function disablePlugin(plugin: Plugin) {
  return readJSON<Plugin>(
    await apiJSON(
      `${pluginURL(plugin.manifest.id)}/disable`,
      {},
      {
        headers: revisionHeaders(plugin),
      },
    ),
  );
}

export async function rollbackPlugin(plugin: Plugin) {
  return readJSON<Plugin>(
    await apiJSON(
      `${pluginURL(plugin.manifest.id)}/rollback`,
      {},
      {
        headers: revisionHeaders(plugin),
      },
    ),
  );
}

export function removePlugin(plugin: Plugin) {
  return apiDelete(pluginURL(plugin.manifest.id), {
    headers: revisionHeaders(plugin),
  });
}

export function pluginActivity(
  id: string,
  signal: AbortSignal,
  page: number,
  size: number,
) {
  return readPage<PluginRun>(
    `${pluginURL(id)}/activity?${pageQuery(page, size)}`,
    signal,
  );
}

export async function retryPluginRun(id: string, run: PluginRun) {
  await expectStatus(
    await apiJSON(
      `${pluginURL(id)}/activity/${run.id}/retry`,
      {},
      {
        headers: revisionHeaders(run),
      },
    ),
    204,
  );
}
