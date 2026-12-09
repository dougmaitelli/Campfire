import { MonitoringPolicy, sampleFreshSeconds } from "../config/policies";
import { DiskAccounting, ResourceState } from "../contracts/domains";
import {
  isRecord as object,
  isEnumValue,
  isNonnegativeNumber as nonnegative,
  isNonnegativeInteger as integer,
} from "../utils/validation";
import i18n from "../i18n";
import { apiFetch, readJSON } from "./client";
import { isSpark, type Spark } from "./sparks";
import { isGameStateView, type GameStateView } from "./gameState";

export interface ResourceUsage {
  // Presentation lifetime supplied by the shared collector's cadence.
  fresh_for_seconds?: number;
  server_id: string;
  // Spark totals use connection state; server samples use runtime state.
  state: ResourceState | "";
  started_at?: number;
  stopped_at?: number;
  cpu_percent: number | null;
  memory_bytes: number | null;
  disk_bytes: number | null;
  // Older Sparks omit this field and report logical file sizes.
  disk_accounting?: DiskAccounting;
  sampled_at: number;
  disk_sampled_at: number;
  sample_age_seconds: number;
  disk_age_seconds: number;
  container_error: string;
  disk_error: string;
  disk_quota_enforced: boolean;
  disk_quota_error: string;
}
export interface MonitoredServer {
  game?: GameStateView;
  id: string;
  name: string;
  spark_id: string;
  spark_name: string;
  cpu_limit: number;
  memory_mb: number;
  disk_mb: number;
  received_at: number;
  usage: ResourceUsage;
}
type Allocated = Pick<MonitoredServer, "cpu_limit" | "memory_mb" | "disk_mb">;
function isAllocated(value: unknown): value is Allocated {
  return (
    object(value) &&
    nonnegative(value.cpu_limit) &&
    integer(value.memory_mb) &&
    integer(value.disk_mb)
  );
}
export interface MonitoredSpark extends Spark {
  allocated?: Allocated;
  usage: ResourceUsage;
}
export interface MonitoringSnapshot {
  allocated?: Allocated;
  sample_interval_seconds: number;
  collected_at: number;
  incomplete: boolean;
  servers: MonitoredServer[];
  sparks?: MonitoredSpark[] | undefined;
}

function nullable(value: unknown) {
  return value === null || nonnegative(value);
}
export function isResourceUsage(value: unknown): value is ResourceUsage {
  return (
    object(value) &&
    typeof value.server_id === "string" &&
    (value.state === "" || isEnumValue(ResourceState, value.state)) &&
    (value.started_at === undefined || integer(value.started_at)) &&
    (value.stopped_at === undefined || integer(value.stopped_at)) &&
    nullable(value.cpu_percent) &&
    (value.memory_bytes === null || integer(value.memory_bytes)) &&
    (value.disk_bytes === null || integer(value.disk_bytes)) &&
    (value.disk_accounting === undefined ||
      isEnumValue(DiskAccounting, value.disk_accounting)) &&
    [
      "sampled_at",
      "disk_sampled_at",
      "sample_age_seconds",
      "disk_age_seconds",
    ].every((key) => integer(value[key])) &&
    typeof value.container_error === "string" &&
    typeof value.disk_error === "string" &&
    typeof value.disk_quota_enforced === "boolean" &&
    typeof value.disk_quota_error === "string"
  );
}
function isMonitoredServer(value: unknown): value is MonitoredServer {
  return (
    object(value) &&
    ["id", "name", "spark_id", "spark_name"].every(
      (key) => typeof value[key] === "string",
    ) &&
    nonnegative(value.cpu_limit) &&
    integer(value.memory_mb) &&
    integer(value.disk_mb) &&
    integer(value.received_at) &&
    (value.game === undefined || isGameStateView(value.game)) &&
    isResourceUsage(value.usage) &&
    value.usage.server_id === value.id
  );
}
export async function readMonitoring(
  signal: AbortSignal,
): Promise<MonitoringSnapshot> {
  const value = await readJSON(
    await apiFetch("/api/v1/monitoring", { signal }),
  );
  if (
    !object(value) ||
    (value.allocated !== undefined && !isAllocated(value.allocated)) ||
    !integer(value.collected_at) ||
    !integer(value.sample_interval_seconds) ||
    value.sample_interval_seconds < 1 ||
    typeof value.incomplete !== "boolean" ||
    !Array.isArray(value.servers) ||
    !value.servers.every(isMonitoredServer) ||
    (value.sparks !== undefined &&
      (!Array.isArray(value.sparks) ||
        !value.sparks.every(
          (spark: unknown) =>
            isSpark(spark) &&
            (!("allocated" in spark) || isAllocated(spark.allocated)) &&
            "usage" in spark &&
            isResourceUsage(spark.usage),
        )))
  )
    throw new Error(i18n.t("monitoring.unexpectedMonitoringResponse"));
  const snapshot = value as unknown as MonitoringSnapshot;
  return {
    ...snapshot,
    sparks: snapshot.sparks?.map((spark) => ({
      ...spark,
      usage: {
        ...spark.usage,
        fresh_for_seconds: sampleFreshSeconds(snapshot.sample_interval_seconds),
      },
    })),
    servers: snapshot.servers.map((server) => ({
      ...server,
      usage: {
        ...server.usage,
        fresh_for_seconds: sampleFreshSeconds(snapshot.sample_interval_seconds),
      },
    })),
  };
}

export function containerFresh(
  usage: ResourceUsage | undefined,
  elapsed: number,
) {
  return (
    usage !== undefined &&
    usage.sampled_at > 0 &&
    usage.sample_age_seconds + elapsed <=
      (usage.fresh_for_seconds ?? MonitoringPolicy.MinimumFreshSeconds) &&
    !usage.container_error
  );
}
export function diskFresh(usage: ResourceUsage | undefined, elapsed: number) {
  return (
    usage !== undefined &&
    usage.disk_sampled_at > 0 &&
    usage.disk_age_seconds + elapsed <=
      Math.max(
        MonitoringPolicy.DiskFreshSeconds,
        usage.fresh_for_seconds ?? 0,
      ) &&
    !usage.disk_error
  );
}
