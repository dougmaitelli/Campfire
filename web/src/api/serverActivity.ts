import { safeGameAttachment } from "./gameEvents";
import i18n from "../i18n";
import type { CrashRecord } from "./crashes";
import { readPage, pageQuery, type Page } from "./pagination";
import { isEnumValue } from "../utils/validation";
import type {
  NotificationKind,
  NotificationTarget,
} from "../contracts/domains";
import {
  ActivityFilterKind,
  ActivityEntryKind,
  ExecutionState,
  JobStatus,
} from "../contracts/domains";
import { apiFetch, apiJSON, expectStatus, readJSON } from "./client";
import { type GameEvent, type GameEventFilterOptions } from "./gameEvents";
import { type Execution } from "./activity";
import { type ServerJob } from "./jobs";
import { type DetectedLogAlert } from "../contracts/logAlerts";
import { type GameFieldLabels } from "./gameFields";

export type ActivityKind = "" | ActivityFilterKind;
export const MAX_ACTIVITY_TIME = 253402300799;
export interface ActivityFilter {
  kind?: ActivityKind;
  search?: string;
  state?: string;
  type?: string;
  from?: number;
  to?: number;
  fields?: Record<string, string>;
  page?: number | undefined;
  page_size?: number | undefined;
}
export interface ActivityEntry {
  key: string;
  kind: ActivityEntryKind;
  source_key?: string;
  source_available: boolean;
  created_at: number;
  title: string;
  state: string;
  delivery_check_pending?: boolean;
  provider?: string;
  destination?: string;
  attachment_name?: string;
  attachment_content_type?: string;
  notification_count: number;
}
export type ActivityPage = Page<ActivityEntry>;
// Activity also carries open-ended provider states, so membership is checked
// without pretending every entry is an execution or a job.
export const activeActivityStates: ReadonlySet<string> = new Set<string>([
  ExecutionState.Pending,
  ExecutionState.Queued,
  ExecutionState.Running,
  ExecutionState.Dispatching,
  JobStatus.Cancelling,
]);
export function activityInProgress(entry: ActivityEntry): boolean {
  return (
    entry.delivery_check_pending === true ||
    activeActivityStates.has(entry.state)
  );
}
export interface ActivityChoices {
  game: GameEventFilterOptions;
}
export interface ActivityNotification {
  binding_id?: string;
  message_id: number;
  name: string;
  body: string;
  severity?: string;
  data?: Record<string, string | number | boolean>;
  field_labels?: GameFieldLabels;
  attachment?: {
    game_event_id: number;
    media: NonNullable<GameEvent["attachments"]>[number];
  };
  attempts: number;
  next_attempt_at: number;
  delivered_at: number;
  error: string;
  can_retry: boolean;
  external_url?: string;
}
export interface ActivityDetails extends ActivityEntry {
  crash?: CrashRecord;
  game_event?: GameEvent;
  alert?: DetectedLogAlert;
  monitoring_alert?: {
    id: string;
    target_type: NotificationTarget.Server;
    target_id: string;
    code: string;
    kind: NotificationKind.Alert | NotificationKind.Recovery;
    severity: string;
    title: string;
    body: string;
    created_at: number;
  };
  operation?: Execution;
  job?: ServerJob;
  notification?: ActivityNotification;
  can_retry_operation: boolean;
}

export function activityQuery(filter: ActivityFilter): URLSearchParams {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(filter))
    if (key !== "fields" && value !== undefined && value !== "")
      query.set(key, String(value));
  for (const [key, value] of Object.entries(filter.fields ?? {}))
    query.set(`data.${key}`, value);
  return query;
}
export function serverActivityURL(
  serverID: string,
  filter: ActivityFilter = {},
  entry?: string,
): string {
  const query = activityQuery(filter);
  if (entry) query.set("entry", entry);
  return `#servers/${encodeURIComponent(serverID)}/activity${query.size ? `?${query}` : ""}`;
}
export function activityFilterFromQuery(
  query: URLSearchParams,
): ActivityFilter {
  const kind = query.get("kind") ?? "";
  const filter: ActivityFilter = {
    kind: isEnumValue(ActivityFilterKind, kind) ? kind : "",
  };
  for (const key of ["search", "type"] as const) {
    const value = query.get(key);
    if (value) filter[key] = value;
  }
  const size = Number(query.get("page_size"));
  if (
    query.has("page_size") &&
    Number.isSafeInteger(size) &&
    size >= 1 &&
    size <= 100
  )
    filter.page_size = size;
  const page = Number(query.get("page") ?? 1);
  if (
    query.has("page") &&
    Number.isSafeInteger(page) &&
    page > 0 &&
    page <= 21474836
  )
    filter.page = page;
  if (
    filter.kind === ActivityFilterKind.Operations ||
    filter.kind === ActivityFilterKind.Alert
  ) {
    const state = query.get("state");
    if (state) filter.state = state;
  }
  for (const key of ["from", "to"] as const) {
    const value = query.get(key);
    const timestamp = Number(value);
    if (
      value &&
      Number.isSafeInteger(timestamp) &&
      timestamp >= 0 &&
      timestamp <= MAX_ACTIVITY_TIME
    )
      filter[key] = timestamp;
  }
  const fields: Record<string, string> = {};
  for (const [key, value] of query)
    if (key.startsWith("data.")) fields[key.slice(5)] = value;
  if (Object.keys(fields).length) filter.fields = fields;
  return filter;
}
export async function readActivity(
  serverID: string,
  filter: ActivityFilter,
  signal: AbortSignal,
): Promise<ActivityPage> {
  return readPage<ActivityEntry>(
    `/api/v1/servers/${encodeURIComponent(serverID)}/activity?${activityQuery(filter)}`,
    signal,
  );
}

export async function readRelatedNotifications(
  serverID: string,
  source: string,
  page: number,
  signal: AbortSignal,
  pageSize?: number,
): Promise<ActivityPage> {
  const query = `?${pageQuery(page, pageSize)}`;
  return readPage<ActivityEntry>(
    `/api/v1/servers/${encodeURIComponent(serverID)}/activity/${encodeURIComponent(source)}/notifications${query}`,
    signal,
  );
}

export async function readActivityDetails(
  serverID: string,
  key: string,
  signal: AbortSignal,
): Promise<ActivityDetails> {
  const value = await readJSON<ActivityDetails>(
    await apiFetch(
      `/api/v1/servers/${encodeURIComponent(serverID)}/activity/${encodeURIComponent(key)}`,
      { signal },
    ),
  );
  const { game_event, crash, monitoring_alert, operation, job, notification } =
    value;
  if (
    value.key !== key ||
    (game_event &&
      (game_event.server_id !== serverID ||
        key !== "game_event:" + game_event.id ||
        (game_event.attachments?.length ?? 0) > 4 ||
        game_event.attachments?.some((media) => !safeGameAttachment(media)))) ||
    (notification?.attachment &&
      !safeGameAttachment(notification.attachment.media)) ||
    (value.alert && key !== "console_alert:" + value.alert.id) ||
    (crash &&
      (value.kind !== ActivityEntryKind.Alert ||
        key !== "crash:" + crash.id)) ||
    (monitoring_alert &&
      (monitoring_alert.target_id !== serverID ||
        key !== "monitoring_alert:" + monitoring_alert.id)) ||
    (operation &&
      (operation.server_id !== serverID ||
        key !== "operation:" + operation.id)) ||
    (job &&
      (key !== "job:" + job.id ||
        ![job.source_server_id, job.target_server_id].includes(serverID))) ||
    (notification?.external_url !== undefined &&
      !/^https:\/\/discord\.com\/channels\/\d+\/\d+\/\d+$/.test(
        notification.external_url,
      ))
  )
    throw new Error(i18n.t("activity.unexpectedActivityResponse"));
  return value;
}
export async function readActivityChoices(
  serverID: string,
  signal: AbortSignal,
): Promise<ActivityChoices> {
  return readJSON<ActivityChoices>(
    await apiFetch(
      `/api/v1/servers/${encodeURIComponent(serverID)}/activity/filters?kind=game`,
      { signal },
    ),
  );
}
export async function retryActivityNotification(
  serverID: string,
  key: string,
): Promise<void> {
  const response = await apiJSON(
    `/api/v1/servers/${encodeURIComponent(serverID)}/activity/${encodeURIComponent(key)}/retry`,
    {},
    { method: "POST" },
  );
  await expectStatus(response, 204);
}
