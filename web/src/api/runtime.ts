import {
  ServerAction,
  type RuntimeState,
  type RuntimeErrorCode,
  type RuntimeUpdateResult,
  type OperationState,
  type LifecycleAction,
  type ReinstallMode,
} from "../contracts/domains";
import type { ServerPort } from "./servers";
import type { ResourceUsage } from "./monitoring";
import type { WorkProgress } from "./workProgress";
import type { BackupMode } from "./backups";
import {
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
  API_REQUEST_TIMEOUT_MS,
} from "./client";
import i18n from "../i18n";

export { ServerAction };

interface RunningResources {
  cpu_limit: number;
  memory_mb: number;
  disk_mb?: number;
  ports: ServerPort[];
}
export interface RuntimeStatus {
  server_id: string;
  state: RuntimeState;
  ready: boolean;
  busy: boolean;
  file_system_busy: boolean;
  running_resources?: RunningResources;
  active_revision?: string;
  verified_disk_mb?: number;
  container_absent?: boolean;
  steamcmd?: boolean;
  game_update_available?: boolean;
  runtime_update_available?: boolean;
  runtime_recovery_pending?: boolean;
  update_incomplete?: boolean;
  can_update_runtime?: boolean;
  runtime_update_result?: RuntimeUpdateResult;
  restart_required?: boolean;
  progress?: string;
  work_progress?: WorkProgress;
  error?: string;
  operation_id?: string;
  operation?: ServerAction;
  operation_state?: OperationState;
  error_code?: RuntimeErrorCode;
  logs?: string;
  metrics?: ResourceUsage;
  log_monitor_error?: string;
  crash_monitor_error?: string;
  disk_quota_enforced: boolean;
  disk_quota_error?: string;
  disk_quota_error_code?: RuntimeErrorCode;
}
async function readStatus(
  response: Response,
  id: string,
  expectedStatus = 200,
): Promise<RuntimeStatus> {
  const status = await readJSON<RuntimeStatus | null>(
    await expectStatus(response, expectedStatus),
  );
  if (status?.server_id !== id)
    throw new Error(i18n.t("runtime.unexpectedRuntimeResponse"));
  return status;
}
export function serverStatus(
  id: string,
  signal: AbortSignal,
): Promise<RuntimeStatus> {
  return apiFetch(`/api/v1/servers/${encodeURIComponent(id)}/status`, {
    signal,
  }).then((response) => readStatus(response, id));
}
export async function listServerStatuses(
  signal: AbortSignal,
): Promise<RuntimeStatus[]> {
  return readJSONArray<RuntimeStatus>(
    await apiFetch("/api/v1/servers/status", { signal }),
  );
}
export type ServerActionRequest =
  | { action: ServerAction.Restore; backup: string }
  | { action: ServerAction.Reinstall; mode?: ReinstallMode }
  | { action: ServerAction.UpdateRuntime; expected_deployment_revision: string }
  | { action: ServerAction.Backup; backup_mode?: BackupMode }
  | {
      action: Exclude<
        LifecycleAction,
        | ServerAction.Restore
        | ServerAction.Reinstall
        | ServerAction.Backup
        | ServerAction.UpdateRuntime
      >;
    };

export function serverAction(
  id: string,
  request: ServerActionRequest,
): Promise<RuntimeStatus> {
  return apiJSON(`/api/v1/servers/${encodeURIComponent(id)}/actions`, request, {
    method: "POST",
    signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS),
  }).then((response) => readStatus(response, id, 202));
}
export function sendConsole(
  id: string,
  command: string,
): Promise<RuntimeStatus> {
  return apiJSON(
    `/api/v1/servers/${encodeURIComponent(id)}/console`,
    { command },
    { method: "POST" },
  ).then((response) => readStatus(response, id));
}
