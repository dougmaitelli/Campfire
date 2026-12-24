import {
  type BackupMode,
  type ScheduleAction,
  type ServerAction,
  ExecutionState,
  type AuditOutcome,
} from "../contracts/domains";
import i18n from "../i18n";
import { isEnumValue } from "../utils/validation";
import {
  APIError,
  apiDelete,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";
import { type User } from "./access";
import { readPage, pageQuery } from "./pagination";

export interface PluginTarget {
  plugin_id: string;
  plugin_action: string;
  plugin_digest: string;
}

export interface Schedule extends Partial<PluginTarget> {
  revision: number;
  plugin_manual?: boolean;
  plugin_unavailable?: boolean;
  backup_stop_server?: boolean;
  backup_mode?: BackupMode;
  id: string;
  server_id: string;
  name: string;
  action: ScheduleAction;
  cron_expression: string;
  time_zone: string;
  only_when_running: boolean;
  next_run_at: number;
  enabled: boolean;
  run_as_user_id: number;
  username: string;
  created_at: number;
}

export interface ScheduleInput extends Partial<PluginTarget> {
  initial_backup?: boolean;
  backup_stop_server?: boolean;
  backup_mode?: BackupMode;
  next_run_at?: number;
  server_id: string;
  name: string;
  action: ScheduleAction;
  command: string;
  cron_expression: string;
  time_zone: string;
  only_when_running: boolean;
  enabled: boolean;
}
export interface Execution extends Partial<PluginTarget> {
  backup_stop_server?: boolean;
  backup_mode?: BackupMode;
  id: string;
  schedule_id: string;
  retry_of: string;
  trigger: "manual" | "schedule" | "plugin";
  recurring: boolean;
  server_id: string;
  server_name: string;
  user_id: number;
  username: string;
  action: ServerAction;
  state: ExecutionState;
  message: string;
  created_at: number;
  started_at: number;
  finished_at: number;
}
export interface ExecutionHistoryItem extends Execution {
  can_retry_operation: boolean;
}
export interface AuditEvent {
  id: string;
  api_token_id?: number;
  user_id: number | null;
  user?: User;
  username: string;
  action: string;
  target: string;
  plugin_id?: string;
  operation_id?: string;
  outcome: AuditOutcome;
  status: number;
  created_at: number;
}

export async function listSchedules(signal: AbortSignal, serverID?: string) {
  const url = `/api/v1/schedules${serverID ? `?server_id=${encodeURIComponent(serverID)}` : ""}`;
  return readJSONArray<Schedule>(await apiFetch(url, { signal }));
}
export function listExecutions(
  signal: AbortSignal,
  page = 1,
  serverID = "",
  scheduleID = "",
  pageSize?: number,
) {
  const query = pageQuery(page, pageSize);
  if (serverID) query.set("server_id", serverID);
  if (scheduleID) query.set("schedule_id", scheduleID);
  return readPage<ExecutionHistoryItem>(
    `/api/v1/schedules/executions?${query}`,
    signal,
  );
}
export function listAudit(
  signal: AbortSignal,
  page = 1,
  action = "",
  target = "",
  pageSize?: number,
) {
  const query = pageQuery(page, pageSize);
  if (action) query.set("action", action);
  if (target) query.set("target", target);
  return readPage<AuditEvent>(`/api/v1/audit?${query}`, signal);
}
export async function previewSchedule(
  expression: string,
  timeZone: string,
  signal: AbortSignal,
): Promise<number[]> {
  const body = await readJSON<{ next_runs: number[] } | null>(
    await apiJSON(
      "/api/v1/schedules/preview",
      {
        cron_expression: expression,
        time_zone: timeZone,
      },
      { method: "POST", signal },
    ),
  );
  if (
    !Array.isArray(body?.next_runs) ||
    body.next_runs.length !== 3 ||
    !body.next_runs.every((t) => Number.isSafeInteger(t) && t > 0)
  )
    throw new Error(i18n.t("activity.unexpectedSchedulePreviewResponse"));
  return body.next_runs;
}

type ScheduleVersion = Pick<Schedule, "id" | "revision">;

function scheduleHeaders({ revision }: ScheduleVersion) {
  return { "If-Match": `"${revision}"` };
}

export function isScheduleConflict(cause: unknown) {
  return cause instanceof APIError && cause.status === 412;
}

export async function saveSchedule(
  input: ScheduleInput,
  current?: ScheduleVersion | null,
): Promise<Schedule> {
  const response = await apiJSON(
    current
      ? `/api/v1/schedules/${encodeURIComponent(current.id)}`
      : "/api/v1/schedules",
    input,
    current ? { method: "PUT", headers: scheduleHeaders(current) } : {},
  );
  const schedule = await readJSON<Schedule | null>(response);
  if (
    typeof schedule?.id !== "string" ||
    !schedule.id.trim() ||
    !Number.isSafeInteger(schedule.revision) ||
    (current && schedule.id !== current.id) ||
    schedule.server_id !== input.server_id
  )
    throw new Error(i18n.t("activity.unexpectedActivityResponse"));
  return schedule;
}
export async function deleteSchedule(current: ScheduleVersion) {
  await apiDelete(`/api/v1/schedules/${encodeURIComponent(current.id)}`, {
    headers: scheduleHeaders(current),
  });
}

export async function setScheduleEnabled(
  current: ScheduleVersion,
  enabled: boolean,
): Promise<Schedule> {
  const schedule = await readJSON<Schedule | null>(
    await apiJSON(
      `/api/v1/schedules/${encodeURIComponent(current.id)}`,
      { enabled },
      { method: "PATCH", headers: scheduleHeaders(current) },
    ),
  );
  if (schedule?.id !== current.id || !Number.isSafeInteger(schedule.revision))
    throw new Error(i18n.t("activity.unexpectedActivityResponse"));
  return schedule;
}

async function readExecutionReceipt(
  response: Response,
  relation: "schedule_id" | "retry_of",
  id: string,
): Promise<Execution> {
  const receipt = await readJSON<Execution | null>(
    await expectStatus(response, 202),
  );
  if (
    typeof receipt?.id !== "string" ||
    !receipt.id.trim() ||
    receipt[relation] !== id ||
    !isEnumValue(ExecutionState, receipt.state)
  )
    throw new Error(i18n.t("activity.unexpectedActivityResponse"));
  return receipt;
}

export async function runSchedule(current: ScheduleVersion) {
  const response = await apiFetch(
    `/api/v1/schedules/${encodeURIComponent(current.id)}/run`,
    { method: "POST", headers: scheduleHeaders(current) },
  );
  await readExecutionReceipt(response, "schedule_id", current.id);
}
export async function retryExecution(id: string): Promise<Execution> {
  return readExecutionReceipt(
    await apiFetch(
      `/api/v1/schedules/executions/${encodeURIComponent(id)}/retry`,
      { method: "POST" },
    ),
    "retry_of",
    id,
  );
}
