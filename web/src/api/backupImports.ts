import { apiDelete, apiJSON, expectStatus, readJSON } from "./client";
import { FILE_LIMIT, encodeBytes } from "./files";
import type { BackupMode } from "./backups";
import { type Ember } from "./embers";
import type { ServerConfiguration } from "./servers";
import { RequestTimeout } from "../config/policies";
import i18n from "../i18n";

export interface BackupImport {
  token: string;
  backup_id?: string;
  mode: BackupMode;
  configuration: ServerConfiguration;
  ember: Ember;
  import_ember: boolean;
}

type BackupPreview = Omit<BackupImport, "configuration"> & {
  configuration: Omit<ServerConfiguration, "ports" | "variables"> & {
    variables?: ServerConfiguration["variables"] | null;
    ports: ServerConfiguration["ports"] | null;
  };
};

export async function cancelBackupImport(token: string): Promise<void> {
  await apiDelete(`/api/v1/backup-imports/${encodeURIComponent(token)}`);
}

export async function beginBackupImport(
  file: File,
  serverID: string | undefined,
  signal: AbortSignal,
  libraryOnly: boolean,
): Promise<string> {
  const begun = await readJSON<{ token: string } | null>(
    await apiJSON(
      "/api/v1/backup-imports",
      {
        server_id: serverID,
        size: file.size,
        name: file.name,
        store_only: libraryOnly,
      },
      { signal },
    ),
  );

  const token = begun?.token;
  if (typeof token !== "string" || !token)
    throw new Error(i18n.t("backupImports.invalidResponse"));
  return token;
}

export async function uploadPortableBackup(
  file: File,
  token: string,
  signal: AbortSignal,
  progress: (bytes: number | null) => void,
): Promise<BackupImport> {
  for (let offset = 0; offset < file.size; offset += FILE_LIMIT) {
    signal.throwIfAborted();
    const bytes = new Uint8Array(
      await file.slice(offset, offset + FILE_LIMIT).arrayBuffer(),
    );
    const response = await apiJSON(
      `/api/v1/backup-imports/${encodeURIComponent(token)}/chunks`,
      { offset, data: encodeBytes(bytes) },
      {
        signal: AbortSignal.any([
          signal,
          AbortSignal.timeout(RequestTimeout.Default),
        ]),
      },
    );
    await readJSON(await expectStatus(response, 200));
    progress(offset + bytes.length);
  }
  progress(null);
  const body = await readJSON<BackupPreview>(
    await apiJSON(
      `/api/v1/backup-imports/${encodeURIComponent(token)}/inspect`,
      {},
      {
        signal: AbortSignal.any([
          signal,
          AbortSignal.timeout(RequestTimeout.Archive),
        ]),
      },
    ),
  );
  return backupPreview(body, token);
}

function backupPreview(
  body: BackupPreview,
  expectedToken?: string,
): BackupImport {
  if (
    typeof body.token !== "string" ||
    !body.token ||
    (expectedToken !== undefined && body.token !== expectedToken) ||
    body.configuration.ports?.length
  )
    throw new Error(i18n.t("backupImports.invalidResponse"));
  return {
    ...body,
    configuration: {
      ...body.configuration,
      variables: body.configuration.variables ?? {},
      ports: [],
    },
  };
}

export async function prepareStoredBackup(
  id: string,
  signal: AbortSignal,
): Promise<BackupImport> {
  return backupPreview(
    await readJSON(
      await apiJSON(
        `/api/v1/backups/${encodeURIComponent(id)}/prepare`,
        {},
        {
          signal: AbortSignal.any([
            signal,
            AbortSignal.timeout(RequestTimeout.Archive),
          ]),
        },
      ),
    ),
  );
}

export async function publishBackupImport(
  serverID: string,
  token: string,
  signal?: AbortSignal,
): Promise<string> {
  const body = await readJSON<{ name: string } | null>(
    await apiJSON(
      `/api/v1/servers/${encodeURIComponent(serverID)}/backup-imports/${encodeURIComponent(token)}`,
      {},
      { signal: signal ?? AbortSignal.timeout(RequestTimeout.Archive) },
    ),
  );
  if (typeof body?.name !== "string" || !body.name)
    throw new Error(i18n.t("backupImports.invalidResponse"));
  return body.name;
}
