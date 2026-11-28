import {
  ScheduleAction,
  ServerAction,
  ExecutionState,
  AuditOutcome,
} from "../contracts/domains";
import { isRecord as object, isEnumValue } from "../utils/validation";
import i18n from "../i18n";
import { apiFetch, readJSON, apiJSON } from "./client";
import { isUser, type User } from "./access";
import type { BackupMode } from "./backups";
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

function strings(value: Record<string, unknown>, keys: string[]) {
  return keys.every((key) => typeof value[key] === "string");
}
function numbers(value: Record<string, unknown>, keys: string[]) {
  return keys.every(
    (key) => typeof value[key] === "number" && Number.isSafeInteger(value[key]),
  );
}
function isSchedule(value: unknown): value is Schedule {
  return (
    object(value) &&
    (value.backup_stop_server === undefined ||
      typeof value.backup_stop_server === "boolean") &&
    (!("backup_mode" in value) ||
      value.backup_mode === "full" ||
      value.backup_mode === "savedata") &&
    strings(value, [
      "id",
      "server_id",
      "name",
      "action",
      "username",
      "cron_expression",
      "time_zone",
    ]) &&
    numbers(value, ["next_run_at", "run_as_user_id", "created_at"]) &&
    isEnumValue(ScheduleAction, value.action) &&
    typeof value.enabled === "boolean" &&
    typeof value.only_when_running === "boolean"
  );
}
export function isExecution(value: unknown): value is Execution {
  return (
    object(value) &&
    (value.backup_stop_server === undefined ||
      typeof value.backup_stop_server === "boolean") &&
    strings(value, [
      "id",
      "schedule_id",
      "retry_of",
      "server_id",
      "server_name",
      "username",
      "action",
      "state",
      "message",
    ]) &&
    numbers(value, ["user_id", "created_at", "started_at", "finished_at"]) &&
    isEnumValue(ServerAction, value.action) &&
    isEnumValue(ExecutionState, value.state) &&
    typeof value.recurring === "boolean"
  );
}
function isAudit(value: unknown): value is AuditEvent {
  return (
    object(value) &&
    (value.api_token_id === undefined ||
      (typeof value.api_token_id === "number" &&
        Number.isSafeInteger(value.api_token_id))) &&
    strings(value, ["id", "username", "action", "target", "outcome"]) &&
    (value.user_id === null ||
      (typeof value.user_id === "number" &&
        Number.isSafeInteger(value.user_id))) &&
    (value.user === undefined || isUser(value.user)) &&
    isEnumValue(AuditOutcome, value.outcome) &&
    numbers(value, ["status", "created_at"])
  );
}
async function collection<T>(
  url: string,
  signal: AbortSignal,
  validate: (value: unknown) => value is T,
): Promise<T[]> {
  const body = await readJSON(await apiFetch(url, { signal }));
  if (!Array.isArray(body) || !body.every(validate))
    throw new Error(i18n.t("activity.unexpectedActivityResponse"));
  return body;
}
export function listSchedules(signal: AbortSignal, serverID?: string) {
  return collection(
    `/api/v1/schedules${serverID ? `?server_id=${encodeURIComponent(serverID)}` : ""}`,
    signal,
    isSchedule,
  );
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
  return readPage(`/api/v1/schedules/executions?${query}`, signal, isExecution);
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
  return readPage(`/api/v1/audit?${query}`, signal, isAudit);
}
async function send(url: string, method: string, input?: unknown) {
  const response = await apiFetch(url, {
    method,
    headers: { "Content-Type": "application/json" },
    ...(input === undefined ? {} : { body: JSON.stringify(input) }),
  });
  if (response.status === 204) return null;
  return readJSON(response);
}
export async function previewSchedule(
  expression: string,
  timeZone: string,
  signal: AbortSignal,
): Promise<number[]> {
  const body = await readJSON(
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
    !object(body) ||
    !Array.isArray(body.next_runs) ||
    body.next_runs.length !== 3 ||
    !body.next_runs.every(
      (value: unknown) =>
        typeof value === "number" && Number.isSafeInteger(value) && value > 0,
    )
  )
    throw new Error(i18n.t("activity.unexpectedSchedulePreviewResponse"));
  return body.next_runs as number[];
}

export async function saveSchedule(
  input: ScheduleInput,
  id?: string,
): Promise<Schedule> {
  const body = await send(
    `/api/v1/schedules${id ? `/${encodeURIComponent(id)}` : ""}`,
    id ? "PUT" : "POST",
    input,
  );
  if (!isSchedule(body))
    throw new Error(i18n.t("activity.unexpectedScheduleResponse"));
  return body;
}
export async function deleteSchedule(id: string) {
  await send(`/api/v1/schedules/${encodeURIComponent(id)}`, "DELETE");
}

export async function setScheduleEnabled(
  id: string,
  enabled: boolean,
): Promise<Schedule> {
  const body = await send(
    `/api/v1/schedules/${encodeURIComponent(id)}`,
    "PATCH",
    { enabled },
  );
  if (!isSchedule(body))
    throw new Error(i18n.t("activity.unexpectedScheduleResponse"));
  return body;
}
export async function runSchedule(id: string) {
  await send(`/api/v1/schedules/${encodeURIComponent(id)}/run`, "POST");
}
export async function retryExecution(id: string): Promise<Execution> {
  const body = await send(
    `/api/v1/schedules/executions/${encodeURIComponent(id)}/retry`,
    "POST",
  );
  if (!isExecution(body))
    throw new Error(i18n.t("activity.unexpectedActivityResponse"));
  return body;
}
