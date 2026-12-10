import {
  hasValidCoverage,
  type AvailabilityHistory,
} from "./availabilityHistory";
import {
  apiDelete,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";
import { PublicServerState } from "../contracts/domains";
import { isEnumValue } from "../utils/validation";
import { StatusPagePolling } from "../config/policies";
import i18n from "../i18n";
import {
  type IntegrationCardStatus,
  type RenderedIntegrationCard,
} from "./integrations";
import { type GameStateView } from "./gameState";
export type { AvailabilityHistory } from "./availabilityHistory";

export interface StatusPageSelection {
  server_id: string;
  name: string;
}
export interface StatusPageInput {
  discord_channel_id?: string;
  title: string;
  slug: string;
  entries: StatusPageSelection[];
}
export interface StatusPage extends StatusPageInput {
  id: string;
}

export interface PublicStatusEntry {
  history?: AvailabilityHistory;
  id: string;
  name: string;
  state: PublicServerState;
  observed_at: number;
  art_url?: string;
  game_address?: string;
  game_state?: GameStateView;
}
export interface PublicStatusPage {
  collected_at: number;
  title: string;
  entries: PublicStatusEntry[];
  poll_seconds: number;
}

type PublicStatusResponse = Omit<PublicStatusPage, "entries"> & {
  entries: (PublicStatusEntry | null)[] | null;
};

function validPublicStatusPage(
  page: PublicStatusResponse | null,
): page is PublicStatusPage {
  return (
    page !== null &&
    Number.isSafeInteger(page.collected_at) &&
    page.collected_at >= 0 &&
    Array.isArray(page.entries) &&
    page.entries.length <= 50 &&
    page.entries.every(
      (entry) =>
        entry !== null &&
        isEnumValue(PublicServerState, entry.state) &&
        Number.isSafeInteger(entry.observed_at) &&
        entry.observed_at >= 0 &&
        (entry.history === undefined || hasValidCoverage(entry.history)),
    ) &&
    Number.isSafeInteger(page.poll_seconds) &&
    page.poll_seconds > 0 &&
    page.poll_seconds <= StatusPagePolling.MaxSeconds
  );
}
export async function listStatusPages(
  signal: AbortSignal,
): Promise<StatusPage[]> {
  return readJSONArray<StatusPage>(
    await apiFetch("/api/v1/status-pages", { signal }),
  );
}
export async function saveStatusPage(
  id: string | undefined,
  input: StatusPageInput,
): Promise<StatusPage> {
  return readJSON<StatusPage>(
    await apiJSON(
      id
        ? `/api/v1/status-pages/${encodeURIComponent(id)}`
        : "/api/v1/status-pages",
      input,
      { method: id ? "PUT" : "POST" },
    ),
  );
}
export async function deleteStatusPage(id: string): Promise<void> {
  await apiDelete(`/api/v1/status-pages/${encodeURIComponent(id)}`);
}

export async function previewStatusPageCard(
  title: string,
  entries: StatusPageSelection[],
  signal: AbortSignal,
) {
  return readJSON<RenderedIntegrationCard>(
    await apiJSON(
      "/api/v1/status-pages/discord/preview",
      { title, entries },
      { signal },
    ),
  );
}

export async function statusPageCardStatus(id: string, signal: AbortSignal) {
  return readJSON<IntegrationCardStatus>(
    await apiFetch(
      `/api/v1/status-pages/${encodeURIComponent(id)}/discord/card`,
      { signal },
    ),
  );
}

export async function retryStatusPageCard(id: string) {
  const response = await apiJSON(
    `/api/v1/status-pages/${encodeURIComponent(id)}/discord/card/retry`,
    {},
  );
  await expectStatus(response, 204);
}

interface PageCardCleanup {
  id: string;
  title: string;
  channel_id: string;
  status: IntegrationCardStatus;
}

export async function listPageCardCleanups(
  signal: AbortSignal,
): Promise<PageCardCleanup[]> {
  return readJSONArray<PageCardCleanup>(
    await apiFetch("/api/v1/status-pages/discord/cleanups", { signal }),
  );
}

export async function readPublicStatusPage(
  slug: string,
  signal: AbortSignal,
): Promise<PublicStatusPage> {
  // The public page neither sends credentials nor invokes session-expiry handling.
  const body = await readJSON<PublicStatusResponse | null>(
    await fetch(`/api/v1/public/status-pages/${encodeURIComponent(slug)}`, {
      signal,
      credentials: "omit",
      redirect: "error",
      cache: "no-store",
      headers: { Accept: "application/json" },
    }),
  );
  if (!validPublicStatusPage(body))
    throw new Error(i18n.t("statusPages.invalidResponse"));
  return body;
}
export function statusPageURL(slug: string): string {
  return `/status/${encodeURIComponent(slug)}`;
}
