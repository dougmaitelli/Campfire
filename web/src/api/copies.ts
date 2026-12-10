import { apiFetch, apiJSON, readJSON, API_REQUEST_TIMEOUT_MS } from "./client";
import type { Server, ServerConfiguration } from "./servers";
import type { Ember } from "./embers";
import type { BackupPolicy } from "./backups";
import i18n from "../i18n";
export interface CopyTemplate {
  server: Server;
  ember: Ember;
  policy: BackupPolicy;
}
export async function getCopyTemplate(
  id: string,
  signal: AbortSignal,
): Promise<CopyTemplate> {
  const template = await readJSON<CopyTemplate>(
    await apiFetch(`/api/v1/servers/${encodeURIComponent(id)}/copy`, {
      signal,
    }),
  );
  if (template.server.id !== id)
    throw new Error(i18n.t("serverCopy.unexpectedResponse"));
  return template;
}
export async function createServerCopy(
  id: string,
  input: ServerConfiguration,
  files: boolean,
  policy: BackupPolicy | null,
  ownerID?: number,
): Promise<Server> {
  return readJSON<Server>(
    await apiJSON(
      `/api/v1/servers/${encodeURIComponent(id)}/copy`,
      {
        ...input,
        copy_files: files,
        policy,
        ...(ownerID ? { owner_user_id: ownerID } : {}),
      },
      { method: "POST", signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS) },
    ),
  );
}
export async function quickCopyServer(
  id: string,
  sparkID: string,
): Promise<Server> {
  return readJSON<Server>(
    await apiJSON(
      `/api/v1/servers/${encodeURIComponent(id)}/quick-copy`,
      { spark_id: sparkID },
      { method: "POST", signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS) },
    ),
  );
}
