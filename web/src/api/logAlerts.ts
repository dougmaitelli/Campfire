import { apiFetch, apiJSON, expectStatus, readJSONArray } from "./client";
import type { DetectedLogAlert } from "../contracts/logAlerts";

export async function listLogAlerts(
  serverID: string,
  signal: AbortSignal,
): Promise<DetectedLogAlert[]> {
  return readJSONArray<DetectedLogAlert>(
    await apiFetch(
      `/api/v1/servers/${encodeURIComponent(serverID)}/log-alerts`,
      { signal },
    ),
  );
}

export async function dismissLogAlert(
  serverID: string,
  id: string,
): Promise<void> {
  const response = await apiJSON(
    `/api/v1/servers/${encodeURIComponent(serverID)}/log-alerts/${encodeURIComponent(id)}/dismiss`,
    {},
    { method: "POST" },
  );
  await expectStatus(response, 204);
}
