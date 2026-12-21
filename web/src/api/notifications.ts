import type {
  NotificationTarget,
  NotificationKind,
  NotificationSeverity,
} from "../contracts/domains";
import i18n from "../i18n";
import { apiFetch, apiJSON, expectStatus, readJSON } from "./client";
import { readPage, pageQuery, type Page } from "./pagination";

export const NOTIFICATIONS_REFRESH_INTERVAL_MS = 5000;

export interface Notification {
  id: number;
  target_type: NotificationTarget;
  target_id: string;
  plugin_id?: string;
  kind: NotificationKind;
  severity: NotificationSeverity;
  title: string;
  body: string;
  created_at: number;
  read_at: number;
}

export async function listNotifications({
  signal,
  page = 1,
  unread = false,
  pageSize,
}: {
  signal: AbortSignal;
  page?: number;
  unread?: boolean;
  pageSize?: number;
}): Promise<Page<Notification>> {
  const query = pageQuery(page, pageSize);
  query.set("unread", String(unread));
  return readPage<Notification>(`/api/v1/notifications?${query}`, signal);
}
export async function unreadNotifications(
  signal: AbortSignal,
): Promise<number> {
  const body = await readJSON<{ unread: number } | null>(
    await apiFetch("/api/v1/notifications/unread", { signal }),
  );
  const unread = body?.unread;
  if (typeof unread !== "number" || !Number.isSafeInteger(unread) || unread < 0)
    throw new Error(i18n.t("notificationsPage.unableToLoadNotifications"));
  return unread;
}
export async function markNotificationRead(id: number, read: boolean) {
  const response = await apiJSON(
    `/api/v1/notifications/${id}/read`,
    { read },
    { method: "PUT" },
  );
  await expectStatus(response, 204);
}
export async function markAllNotificationsRead(through: number) {
  const response = await apiJSON(
    "/api/v1/notifications/read-all",
    { through_id: through },
    { method: "POST" },
  );
  await expectStatus(response, 204);
}
