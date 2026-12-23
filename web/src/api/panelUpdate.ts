import { apiFetch, apiJSON, expectStatus, readJSON } from "./client";

export const PANEL_UPDATE_REFRESH_INTERVAL_MS = 60 * 60 * 1000;

export interface PanelRelease {
  version: string;
  refresh_after: number;
  sections?: { title: string; changes: string[] }[];
}

export function panelReleaseURL(version: string) {
  return `https://github.com/dougmaitelli/Campfire/releases/tag/${encodeURIComponent(version)}`;
}

const changelogPath = "/api/v1/panel/changelog";

export async function reservePanelChangelog(
  version: string,
  tab: string,
  signal: AbortSignal,
) {
  const response = await apiJSON(changelogPath, { version, tab }, { signal });
  if (response.status === 204) return undefined;
  const release = await readJSON<PanelRelease>(response);
  return release.version === version ? release : undefined;
}

export async function acknowledgePanelChangelog(version: string, tab: string) {
  await expectStatus(
    await apiJSON(
      changelogPath,
      { version, tab },
      { method: "PUT", keepalive: true },
    ),
    204,
  );
}

export async function availablePanelVersion(signal: AbortSignal) {
  const status = await readJSON<{ available_version?: string } | null>(
    await apiFetch("/api/v1/panel/update-status", { signal }),
  );
  return typeof status?.available_version === "string"
    ? status.available_version
    : undefined;
}
