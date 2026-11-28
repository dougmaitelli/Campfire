import { apiFetch, readJSON } from "./client";
import { isRecord } from "../utils/validation";
import i18n from "../i18n";

export interface AvailabilityHistory {
  from: number;
  to: number;
  interval: number;
  points: { online_seconds: number; offline_seconds: number }[];
}
export function isAvailabilityHistory(v: unknown): v is AvailabilityHistory {
  return (
    isRecord(v) &&
    typeof v.from === "number" &&
    Number.isSafeInteger(v.from) &&
    v.from >= 0 &&
    typeof v.to === "number" &&
    Number.isSafeInteger(v.to) &&
    v.interval === 300 &&
    v.from % v.interval === 0 &&
    v.to - v.from === 86400 &&
    Array.isArray(v.points) &&
    v.points.length === 288 &&
    v.points.every(
      (point: unknown) =>
        isRecord(point) &&
        typeof point.online_seconds === "number" &&
        Number.isSafeInteger(point.online_seconds) &&
        point.online_seconds >= 0 &&
        typeof point.offline_seconds === "number" &&
        Number.isSafeInteger(point.offline_seconds) &&
        point.offline_seconds >= 0 &&
        point.online_seconds + point.offline_seconds <= 300,
    )
  );
}
export async function readAvailabilityHistory(
  serverID: string,
  signal: AbortSignal,
): Promise<AvailabilityHistory> {
  const body = await readJSON(
    await apiFetch(
      `/api/v1/servers/${encodeURIComponent(serverID)}/availability/history`,
      { signal },
    ),
  );
  if (!isAvailabilityHistory(body))
    throw new Error(i18n.t("uptimeHistory.invalid"));
  return body;
}
