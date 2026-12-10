import {
  API_REQUEST_TIMEOUT_MS,
  apiDelete,
  apiFetch,
  apiJSON,
  readJSON,
  readJSONArray,
} from "./client";

import type { Ember } from "../contracts/ember";
import i18n from "../i18n";
export type {
  Ember,
  EmberVariable,
  EmberVariableValidation,
  EmberConfigFile,
} from "../contracts/ember";

export async function listEmbers(signal: AbortSignal): Promise<Ember[]> {
  return readJSONArray<Ember>(await apiFetch("/api/v1/embers", { signal }));
}

export async function deleteEmber(id: string): Promise<void> {
  await apiDelete(`/api/v1/embers/${encodeURIComponent(id)}`);
}

export async function importEmber(
  definition: string,
  acknowledgeWarnings: boolean,
  sourceURL?: string,
  replaceID?: string,
): Promise<Ember> {
  return readJSON<Ember>(
    await apiJSON(
      replaceID
        ? `/api/v1/embers/${encodeURIComponent(replaceID)}`
        : "/api/v1/embers",
      {
        definition,
        acknowledge_warnings: acknowledgeWarnings,
        source_url: sourceURL,
      },
      { method: replaceID ? "PUT" : "POST" },
    ),
  );
}

export interface CatalogEntry {
  slug: string;
  art_url?: string;
  preview_url: string;
  update_url: string;
}
type OfficialCatalog = { commit: string; entries: CatalogEntry[] };

export async function listOfficialCatalog(
  signal: AbortSignal,
): Promise<OfficialCatalog> {
  const body = await readJSON<OfficialCatalog | null>(
    await apiFetch("/api/v1/embers/catalog", { signal }),
  );
  if (!Array.isArray(body?.entries))
    throw new Error(i18n.t("client.unableToCompleteTheRequest"));
  return body;
}

export interface ImportIssue {
  field: string;
  message: string;
  informational?: boolean;
}
export interface EmberPreview {
  format: string;
  definition: string;
  ember: Ember | null;
  warnings: ImportIssue[];
  errors: ImportIssue[];
}

async function readPreview(response: Response): Promise<EmberPreview> {
  return readJSON<EmberPreview>(response);
}

export async function previewEmberDefinition(
  definition: string,
  sourceURL?: string,
  signal?: AbortSignal,
): Promise<EmberPreview> {
  return readPreview(
    await apiJSON(
      "/api/v1/embers/preview",
      {
        definition,
        source_url: sourceURL,
      },
      {
        method: "POST",
        signal: signal
          ? AbortSignal.any([
              signal,
              AbortSignal.timeout(API_REQUEST_TIMEOUT_MS),
            ])
          : null,
      },
    ),
  );
}

export async function previewEmberURL(url: string): Promise<EmberPreview> {
  return readPreview(
    await apiJSON("/api/v1/embers/preview-url", { url }, { method: "POST" }),
  );
}

export interface EmberUpdate {
  id: string;
  ember_id: string;
  checked_at: number;
  available: boolean;
  error?: string | undefined;
}

function readEmberUpdate(value: Omit<EmberUpdate, "id">): EmberUpdate {
  return { ...value, id: value.ember_id };
}

export async function listEmberUpdates(
  signal: AbortSignal,
): Promise<EmberUpdate[]> {
  const body = await readJSONArray<Omit<EmberUpdate, "id">>(
    await apiFetch("/api/v1/embers/updates", { signal }),
  );
  return body.map(readEmberUpdate);
}

export async function checkEmberUpdate(id: string): Promise<EmberUpdate> {
  return readEmberUpdate(
    await readJSON(
      await apiJSON(
        `/api/v1/embers/${encodeURIComponent(id)}/check-update`,
        {},
        { method: "POST", signal: AbortSignal.timeout(30000) },
      ),
    ),
  );
}

export async function downloadEmberUpdate(id: string): Promise<EmberPreview> {
  return readPreview(
    await apiJSON(
      `/api/v1/embers/${encodeURIComponent(id)}/download-update`,
      {},
      { method: "POST", signal: AbortSignal.timeout(30000) },
    ),
  );
}
