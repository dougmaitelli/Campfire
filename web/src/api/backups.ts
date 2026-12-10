import {
  BackupMode,
  BackupState,
  type BackupStorage,
} from "../contracts/domains";
import i18n from "../i18n";
import {
  API_READ_TIMEOUT_MS,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";

import type { WorkProgress } from "./workProgress";

export { BackupMode };

export interface Backup {
  work_progress?: WorkProgress;
  id: string;
  display_name: string;
  pinned: boolean;
  portable: boolean;
  mode: BackupMode;
  name: string;
  size: number;
  modified_at: string;
  local: boolean;
  remote: boolean;
  state: BackupState;
  error?: string;
}

export type RetentionPreset = "" | "daily_3" | "daily_7" | "weekly" | "monthly";
export interface BackupRetention {
  local_preset?: RetentionPreset;
  remote_preset?: RetentionPreset;
  local_keep_last: number;
  local_max_age_days: number;
  remote_keep_last: number;
  remote_max_age_days: number;
}

export interface BackupPolicy extends BackupRetention {
  storage: BackupStorage;
  savedata?: BackupRetention;
}

export interface CatalogBackup extends Backup {
  can_download: boolean;
  can_edit: boolean;
  can_delete: boolean;
  can_create_server: boolean;
  server_id: string;
  server_name: string;
  local_spark_id: string;
  local_spark_name: string;
}

export type CatalogBackupResponse = Backup & {
  server_id?: string | null;
  server_name: string;
  local_spark_id?: string;
  local_spark_name?: string;
  can_download?: boolean;
  can_edit?: boolean;
  can_delete?: boolean;
  can_create_server?: boolean;
};

export async function listAllBackups(
  signal: AbortSignal,
): Promise<CatalogBackup[]> {
  const body = await readJSONArray<CatalogBackupResponse>(
    await apiFetch("/api/v1/backups", { signal }),
  );
  return body.map((b) => ({
    ...b,
    server_id: b.server_id ?? "",
    local_spark_id: b.local_spark_id ?? "",
    local_spark_name: b.local_spark_name ?? "",
    can_download: b.can_download === true,
    can_edit: b.can_edit === true,
    can_delete: b.can_delete === true,
    can_create_server: b.can_create_server === true,
  }));
}

export async function getBackupPolicy(
  id: string,
  signal: AbortSignal,
): Promise<{ policy: BackupPolicy; s3_available: boolean }> {
  return readJSON<{ policy: BackupPolicy; s3_available: boolean }>(
    await apiFetch(`/api/v1/servers/${encodeURIComponent(id)}/backup-policy`, {
      signal,
    }),
  );
}

export interface BackupListing {
  entries: Backup[];
  policy: BackupPolicy;
  s3_available: boolean;
}

type BackupListingResponse = Omit<BackupListing, "policy"> & {
  server_id: string;
  policy: BackupPolicy | null;
};

export async function listBackups(
  id: string,
  signal: AbortSignal,
): Promise<BackupListing> {
  const body = await readJSON<BackupListingResponse | null>(
    await apiFetch(`/api/v1/servers/${encodeURIComponent(id)}/backups`, {
      signal,
    }),
  );
  if (body?.server_id !== id || !Array.isArray(body.entries) || !body.policy)
    throw new Error(i18n.t("backups.unexpectedBackupResponse"));
  return {
    entries: body.entries,
    policy: body.policy,
    s3_available: body.s3_available,
  };
}

export async function saveBackupPolicy(
  id: string,
  policy: BackupPolicy,
): Promise<BackupPolicy> {
  return readJSON<BackupPolicy>(
    await apiJSON(
      `/api/v1/servers/${encodeURIComponent(id)}/backup-policy`,
      policy,
      { method: "PUT", signal: AbortSignal.timeout(API_READ_TIMEOUT_MS) },
    ),
  );
}

async function requestBackupDeletion(url: string): Promise<void> {
  const response = await apiFetch(url, {
    method: "DELETE",
    signal: AbortSignal.timeout(30000),
  });
  const receipt = await readJSON<{ state: BackupState } | null>(
    await expectStatus(response, 202),
  );
  if (receipt?.state !== BackupState.Deleting)
    throw new Error(i18n.t("backups.unexpectedBackupResponse"));
}

export async function deleteBackup(
  id: string,
  name: string,
  storage: BackupStorage,
): Promise<void> {
  await requestBackupDeletion(
    `/api/v1/servers/${encodeURIComponent(id)}/backups/${encodeURIComponent(name)}?storage=${storage}`,
  );
}

export function archiveURL(id: string): string {
  return `/api/v1/backups/${encodeURIComponent(id)}`;
}

export async function deleteArchive(id: string): Promise<void> {
  await requestBackupDeletion(archiveURL(id));
}

export async function updateBackup(
  id: string,
  changes: { display_name?: string; pinned?: boolean },
): Promise<Backup> {
  return readJSON<Backup>(
    await apiJSON(archiveURL(id), changes, {
      method: "PATCH",
      signal: AbortSignal.timeout(API_READ_TIMEOUT_MS),
    }),
  );
}
