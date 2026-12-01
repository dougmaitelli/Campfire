import { apiFetch, readJSON } from "./client";
import { isRecord, isEnumValue } from "../utils/validation";
import { AuditOutcome } from "../contracts/domains";
import i18n from "../i18n";

interface Action {
  id: string;
  action: string;
  target: string;
  outcome: AuditOutcome;
  created_at: number;
}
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
export interface Diagnostics {
  status: "connected" | "offline" | "disabled" | "unsupported" | "unavailable";
  protocol: number;
  version: string;
  round_trip_ms?: number;
  clock_offset_ms?: number;
  live?: Live;
}
const count = (v: unknown): v is number =>
  typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
function invalid(): never {
  throw new Error(i18n.t("fleet.invalid"));
}
export async function readPersonalHistory(
  signal: AbortSignal,
): Promise<PersonalHistory> {
  const v: unknown = await readJSON(
    await apiFetch("/api/v1/auth/profile/history", { signal }),
  );
  if (
    !isRecord(v) ||
    !count(v.retention_days) ||
    !Array.isArray(v.items) ||
    v.items.length > 50 ||
    !v.items.every(
      (a: unknown) =>
        isRecord(a) &&
        typeof a.id === "string" &&
        typeof a.action === "string" &&
        typeof a.target === "string" &&
        isEnumValue(AuditOutcome, a.outcome) &&
        count(a.created_at),
    )
  )
    return invalid();
  return v as unknown as PersonalHistory;
}
function isLive(v: unknown): v is Live {
  return (
    isRecord(v) &&
    count(v.clock_ms) &&
    (v.logical_cpus === undefined ||
      (count(v.logical_cpus) && v.logical_cpus > 0)) &&
    (v.load_1 === null ||
      (typeof v.load_1 === "number" &&
        Number.isFinite(v.load_1) &&
        v.load_1 >= 0)) &&
    [v.disk_total_bytes, v.disk_used_bytes].every(
      (x) => x === undefined || count(x),
    ) &&
    [v.memory_total_bytes, v.memory_free_bytes, v.disk_available_bytes].every(
      (x) => x === null || count(x),
    )
  );
}
export async function readDiagnostics(
  id: string,
  signal: AbortSignal,
): Promise<Diagnostics> {
  const v: unknown = await readJSON(
    await apiFetch(`/api/v1/sparks/${encodeURIComponent(id)}/diagnostics`, {
      signal,
    }),
  );
  if (
    !isRecord(v) ||
    typeof v.status !== "string" ||
    ![
      "connected",
      "offline",
      "disabled",
      "unsupported",
      "unavailable",
    ].includes(v.status) ||
    typeof v.version !== "string" ||
    !count(v.protocol) ||
    (v.status === "connected" ? !isLive(v.live) : v.live !== undefined) ||
    (v.round_trip_ms !== undefined && !count(v.round_trip_ms)) ||
    (v.clock_offset_ms !== undefined &&
      !Number.isSafeInteger(v.clock_offset_ms))
  )
    return invalid();
  return v as unknown as Diagnostics;
}
