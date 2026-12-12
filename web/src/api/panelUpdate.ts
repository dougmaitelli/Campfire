import { apiFetch, readJSON } from "./client";

export const PANEL_UPDATE_REFRESH_INTERVAL_MS = 60 * 60 * 1000;

export async function availablePanelVersion(signal: AbortSignal) {
  const status = await readJSON<{ available_version?: string } | null>(
    await apiFetch("/api/v1/panel/update-status", { signal }),
  );
  return typeof status?.available_version === "string"
    ? status.available_version
    : undefined;
}
