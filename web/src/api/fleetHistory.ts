import { apiFetch, readJSON } from "./client";
import type { AuditEvent } from "./activity";
import i18n from "../i18n";

type Action = Pick<
  AuditEvent,
  | "id"
  | "action"
  | "target"
  | "plugin_id"
  | "operation_id"
  | "outcome"
  | "created_at"
>;
export interface PersonalHistory {
  items: Action[];
  retention_days: number;
}
interface Live {
  clock_ms: number;
  load_1: number | null;
  logical_cpus?: number;
  memory_total_bytes: number | null;
  memory_free_bytes: number | null;
  disk_available_bytes: number | null;
  disk_used_bytes?: number;
  disk_total_bytes?: number;
}
interface ProbeVersion {
  protocol: number;
  version: string;
}
export type Diagnostics = ProbeVersion &
  (
    | {
        status: "connected";
        live: Live;
        round_trip_ms?: number;
        clock_offset_ms?: number;
      }
    | { status: "offline" | "disabled" | "unsupported" | "unavailable" }
  );

type WireProbe = ProbeVersion & {
  status: string;
  live?: Live | null;
  round_trip_ms?: number;
  clock_offset_ms?: number;
};

function validProbe(probe: WireProbe | null): probe is Diagnostics {
  if (!probe) return false;
  return probe.status === "connected"
    ? !!probe.live
    : ["offline", "disabled", "unsupported", "unavailable"].includes(
        probe.status,
      ) && !("live" in probe);
}

export async function readPersonalHistory(
  signal: AbortSignal,
): Promise<PersonalHistory> {
  const history = await readJSON<PersonalHistory | null>(
    await apiFetch("/api/v1/auth/profile/history", { signal }),
  );
  if (!Array.isArray(history?.items)) throw new Error(i18n.t("fleet.failed"));
  return history;
}

export async function readDiagnostics(
  id: string,
  signal: AbortSignal,
): Promise<Diagnostics> {
  const probe = await readJSON<WireProbe | null>(
    await apiFetch(`/api/v1/sparks/${encodeURIComponent(id)}/diagnostics`, {
      signal,
    }),
  );
  if (!validProbe(probe)) throw new Error(i18n.t("fleet.failed"));
  return probe;
}
