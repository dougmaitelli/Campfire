import i18n from "../i18n";
import { apiFetch, readJSON } from "./client";

export interface ResourceHistory {
  from: number;
  to: number;
  interval_seconds: number;
  samples: {
    collected_at: number;
    cpu_limit: number;
    usage: {
      cpu_percent: number | null;
      cpu_allocation_percent?: number;
      memory_bytes: number | null;
    };
  }[];
}

export async function readResourceHistory(
  serverID: string,
  hours: number,
  signal: AbortSignal,
): Promise<ResourceHistory> {
  const to = Math.floor(Date.now() / 1000);
  const query = new URLSearchParams({
    from: String(to - hours * 3600),
    to: String(to),
    limit: "240",
  });
  const value = await readJSON<ResourceHistory | null>(
    await apiFetch(
      `/api/v1/servers/${encodeURIComponent(serverID)}/metrics/history?${query}`,
      { signal },
    ),
  );
  if (
    !value ||
    !Number.isSafeInteger(value.from) ||
    value.from < 0 ||
    !Number.isSafeInteger(value.to) ||
    value.to < value.from ||
    !Number.isSafeInteger(value.interval_seconds) ||
    value.interval_seconds < 1 ||
    !Array.isArray(value.samples)
  )
    throw new Error(i18n.t("resourceHistory.unexpectedResponse"));
  return value;
}
