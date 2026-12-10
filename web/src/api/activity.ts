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
  apiDelete,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";
import { type User } from "./access";
import { readPage, pageQuery } from "./pagination";

export interface Schedule {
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

export interface ScheduleInput {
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
export interface Execution {
  backup_stop_server?: boolean;
  backup_mode?: BackupMode;
  id: string;
  schedule_id: string;
  retry_of: string;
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
export interface AuditEvent {
  id: string;
  api_token_id?: number;
  user_id: number | null;
  user?: User;
  username: string;
  action: string;
  target: string;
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
  return readPage<Execution>(`/api/v1/schedules/executions?${query}`, signal);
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

export async function saveSchedule(
  input: ScheduleInput,
  id?: string,
): Promise<Schedule> {
  const response = await apiJSON(
    `/api/v1/schedules${id ? `/${encodeURIComponent(id)}` : ""}`,
    input,
    { method: id ? "PUT" : "POST" },
  );
  const schedule = await readJSON<Schedule | null>(response);
  if (
    typeof schedule?.id !== "string" ||
    !schedule.id.trim() ||
    (id !== undefined && schedule.id !== id) ||
    schedule.server_id !== input.server_id
  )
    throw new Error(i18n.t("activity.unexpectedActivityResponse"));
  return schedule;
}
export async function deleteSchedule(id: string) {
  await apiDelete(`/api/v1/schedules/${encodeURIComponent(id)}`);
}

export async function setScheduleEnabled(
  id: string,
  enabled: boolean,
): Promise<Schedule> {
  const schedule = await readJSON<Schedule | null>(
    await apiJSON(
      `/api/v1/schedules/${encodeURIComponent(id)}`,
      { enabled },
      { method: "PATCH" },
    ),
  );
  if (schedule?.id !== id)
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

export async function runSchedule(id: string) {
  const response = await apiFetch(
    `/api/v1/schedules/${encodeURIComponent(id)}/run`,
    { method: "POST" },
  );
  await readExecutionReceipt(response, "schedule_id", id);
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
