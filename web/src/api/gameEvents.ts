import { GameLimits } from "../config/policies";
import { apiFetch, readJSON } from "./client";
import { gameFieldLabel, type GameFieldLabels } from "./gameFields";

export interface GameAttachment {
  id: string;
  name: string;
  content_type: "image/png" | "image/jpeg" | "video/mp4" | "video/webm";
  size: number;
}

export function gameMediaURL(
  serverID: string,
  eventID: number,
  attachmentID: string,
) {
  return `/api/v1/servers/${encodeURIComponent(serverID)}/events/${eventID}/media/${encodeURIComponent(attachmentID)}`;
}

export interface GameEvent {
  id: number;
  server_id: string;
  spark_id: string;
  event_id: string;
  type: string;
  title: string;
  occurred_at: string;
  received_at: number;
  data: Record<string, string | number | boolean>;
  field_labels?: GameFieldLabels;
  attachments?: GameAttachment[];
}

export interface GameEventFilterOptions {
  types: string[];
  fields: Record<string, string[]>;
  field_labels?: Record<string, GameFieldLabels>;
}

// All-types filters use a label only when the reporting event types agree.
export function gameEventFieldLabel(
  options: GameEventFilterOptions | null | undefined,
  type: string | null,
  key: string,
): string {
  if (type) {
    const labels = options?.field_labels;
    return gameFieldLabel(
      labels && Object.hasOwn(labels, type) ? labels[type] : undefined,
      key,
    );
  }
  const labels = Object.values(options?.field_labels ?? {})
    .filter((fields) => Object.hasOwn(fields, key))
    .map((fields) => gameFieldLabel(fields, key));
  return labels.length && labels.every((label) => label === labels[0])
    ? labels[0]!
    : key;
}

export function safeGameAttachment(media: GameAttachment | null): boolean {
  return (
    typeof media?.id === "string" &&
    /^[A-Za-z0-9_-]{1,64}$/.test(media.id) &&
    typeof media.name === "string" &&
    media.name.length > 0 &&
    media.name.length <= GameLimits.MediaNameLength &&
    ["image/png", "image/jpeg", "video/mp4", "video/webm"].includes(
      media.content_type,
    ) &&
    Number.isSafeInteger(media.size) &&
    media.size > 0 &&
    media.size <= GameLimits.MediaBytes
  );
}

export async function readGameEventFilterOptions(
  serverID: string,
  signal: AbortSignal,
): Promise<GameEventFilterOptions> {
  return readJSON<GameEventFilterOptions>(
    await apiFetch(
      `/api/v1/servers/${encodeURIComponent(serverID)}/events/filters`,
      { signal },
    ),
  );
}
