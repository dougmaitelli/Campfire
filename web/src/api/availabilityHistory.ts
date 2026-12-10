import { apiFetch, readJSON } from "./client";
import i18n from "../i18n";
export interface AvailabilityHistory {
  from: number;
  to: number;
  interval: number;
  points: { online_seconds: number; offline_seconds: number }[];
}
// Graphs cover one aligned day. Unknown time is the unused portion of each bucket.
export function hasValidCoverage(h: AvailabilityHistory | null): boolean {
  return (
    h?.interval === 300 &&
    Number.isSafeInteger(h.from) &&
    Number.isSafeInteger(h.to) &&
    h.from >= 0 &&
    h.from % h.interval === 0 &&
    h.to - h.from === 86400 &&
    Array.isArray(h.points) &&
    h.points.length === 288 &&
    h.points.every(
      (p: AvailabilityHistory["points"][number] | null) =>
        p !== null &&
        Number.isSafeInteger(p.online_seconds) &&
        Number.isSafeInteger(p.offline_seconds) &&
        p.online_seconds >= 0 &&
        p.offline_seconds >= 0 &&
        p.online_seconds + p.offline_seconds <= h.interval,
    )
  );
}
export async function readAvailabilityHistory(
  serverID: string,
  signal: AbortSignal,
): Promise<AvailabilityHistory> {
  const history = await readJSON<AvailabilityHistory>(
    await apiFetch(
      `/api/v1/servers/${encodeURIComponent(serverID)}/availability/history`,
      { signal },
    ),
  );
  if (!hasValidCoverage(history))
    throw new Error(i18n.t("uptimeHistory.invalid"));
  return history;
}
