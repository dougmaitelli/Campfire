import { isEnumValue } from "../utils/validation";
import {
  RuntimeState,
  RuntimeErrorCode,
  ServerAction,
  OperationState,
  type ReinstallMode,
  type LifecycleAction,
} from "../contracts/domains";
import i18n from "../i18n";
import { apiFetch, readJSON, API_REQUEST_TIMEOUT_MS, apiJSON } from "./client";
import type { BackupMode } from "./backups";
import { isWorkProgress, type WorkProgress } from "./workProgress";

import { isServerPort, type ServerPort } from "./servers";

export { ServerAction };

interface RunningResources {
  cpu_limit: number;
  memory_mb: number;
  disk_mb?: number;
  ports: ServerPort[];
}
function isRunningResources(value: unknown): value is RunningResources {
  return (
    typeof value === "object" &&
    value !== null &&
    "cpu_limit" in value &&
    typeof value.cpu_limit === "number" &&
    "memory_mb" in value &&
    typeof value.memory_mb === "number" &&
    (!("disk_mb" in value) || typeof value.disk_mb === "number") &&
    "ports" in value &&
    Array.isArray(value.ports) &&
    value.ports.every(isServerPort)
  );
}

export interface RuntimeStatus {
  steamcmd?: boolean;
  game_update_available?: boolean;
  update_incomplete?: boolean;
  server_id: string;
  state: RuntimeState;
  ready: boolean;
  busy: boolean;
  file_system_busy: boolean;
  restart_required?: boolean;
  running_resources?: RunningResources;
  progress?: string;
  work_progress?: WorkProgress;
  error?: string;
  operation_id?: string;
  operation?: ServerAction;
  operation_state?: OperationState;
  error_code?: RuntimeErrorCode;
  logs?: string;
  log_monitor_error?: string;
  crash_monitor_error?: string;
  disk_quota_enforced: boolean;
  disk_quota_error?: string;
  disk_quota_error_code?: RuntimeErrorCode;
}

function isRuntimeStatus(value: unknown): value is RuntimeStatus {
  return (
    typeof value === "object" &&
    value !== null &&
    "server_id" in value &&
    typeof value.server_id === "string" &&
    "state" in value &&
    isEnumValue(RuntimeState, value.state) &&
    "ready" in value &&
    typeof value.ready === "boolean" &&
    "busy" in value &&
    typeof value.busy === "boolean" &&
    "file_system_busy" in value &&
    typeof value.file_system_busy === "boolean" &&
    (!("update_incomplete" in value) ||
      typeof value.update_incomplete === "boolean") &&
    (!("game_update_available" in value) ||
      typeof value.game_update_available === "boolean") &&
    (!("steamcmd" in value) || typeof value.steamcmd === "boolean") &&
    (!("running_resources" in value) ||
      isRunningResources(value.running_resources)) &&
    (!("restart_required" in value) ||
      typeof value.restart_required === "boolean") &&
    "disk_quota_enforced" in value &&
    typeof value.disk_quota_enforced === "boolean" &&
    [
      "progress",
      "error",
      "operation_id",
      "logs",
      "disk_quota_error",
      "log_monitor_error",
      "crash_monitor_error",
    ].every(
      (key) => !(key in value) || typeof Reflect.get(value, key) === "string",
    ) &&
    (!("work_progress" in value) || isWorkProgress(value.work_progress)) &&
    (!("operation" in value) || isEnumValue(ServerAction, value.operation)) &&
    (!("error_code" in value) ||
      isEnumValue(RuntimeErrorCode, value.error_code)) &&
    (!("disk_quota_error_code" in value) ||
      isEnumValue(RuntimeErrorCode, value.disk_quota_error_code)) &&
    (!("operation_state" in value) ||
      isEnumValue(OperationState, value.operation_state))
  );
}

async function readStatus(
  response: Response,
  id: string,
): Promise<RuntimeStatus> {
  const result = await readJSON(response);
  if (!isRuntimeStatus(result) || result.server_id !== id)
    throw new Error(i18n.t("runtime.unexpectedRuntimeResponse"));
  return result;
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
  const result = await readJSON(
    await apiFetch("/api/v1/servers/status", { signal }),
  );
  if (!Array.isArray(result) || !result.every(isRuntimeStatus))
    throw new Error(i18n.t("runtime.unexpectedRuntimeResponse"));
  return result;
}

export function serverAction(
  id: string,
  action: LifecycleAction,
  backup?: string,
  mode?: ReinstallMode,
  backupMode?: BackupMode,
): Promise<RuntimeStatus> {
  return apiJSON(
    `/api/v1/servers/${encodeURIComponent(id)}/actions`,
    { action, backup, mode, backup_mode: backupMode },
    { method: "POST", signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS) },
  ).then((response) => readStatus(response, id));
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
