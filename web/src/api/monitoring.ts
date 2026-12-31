import { MonitoringPolicy, sampleFreshSeconds } from "../config/policies";
import type { DiskAccounting, ResourceState } from "../contracts/domains";
import type { Spark } from "./sparks";
import type { GameStateView } from "./gameState";
import { apiFetch, readJSON } from "./client";
import i18n from "../i18n";
export interface ResourceUsage {
  fresh_for_seconds?: number;
  disk_fresh_for_seconds?: number;
  server_id: string;
  state: ResourceState | "";
  started_at?: number;
  stopped_at?: number;
  cpu_percent: number | null;
  memory_bytes: number | null;
  disk_bytes: number | null;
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
export interface MonitoredSpark extends Spark {
  allocated: Allocated;
  usage: ResourceUsage;
}
export interface MonitoringSnapshot {
  allocated: Allocated;
  sample_interval_seconds: number;
  sample_fresh_for_seconds?: number;
  disk_fresh_for_seconds: number;
  collected_at: number;
  incomplete: boolean;
  servers: MonitoredServer[];
  sparks?: MonitoredSpark[] | undefined;
}
function validSeconds(value: number) {
  return Number.isSafeInteger(value) && value > 0;
}
export async function readMonitoring(
  signal: AbortSignal,
): Promise<MonitoringSnapshot> {
  const snapshot = await readJSON<MonitoringSnapshot | null>(
    await apiFetch("/api/v1/monitoring", { signal }),
  );
  if (
    !snapshot ||
    !validSeconds(snapshot.sample_interval_seconds) ||
    (snapshot.sample_fresh_for_seconds !== undefined &&
      !validSeconds(snapshot.sample_fresh_for_seconds)) ||
    !validSeconds(snapshot.disk_fresh_for_seconds) ||
    !Array.isArray(snapshot.servers) ||
    (snapshot.sparks !== undefined && !Array.isArray(snapshot.sparks))
  )
    throw new Error(i18n.t("monitoring.unexpectedMonitoringResponse"));
  const freshForSeconds =
    snapshot.sample_fresh_for_seconds ??
    sampleFreshSeconds(snapshot.sample_interval_seconds);
  const withFreshness = <T extends { usage: ResourceUsage }>(item: T) => ({
    ...item,
    usage: {
      ...item.usage,
      fresh_for_seconds: freshForSeconds,
      disk_fresh_for_seconds: snapshot.disk_fresh_for_seconds,
    },
  });
  return {
    ...snapshot,
    servers: snapshot.servers.map((server) => {
      if (server.id !== server.usage.server_id)
        throw new Error(i18n.t("monitoring.unexpectedMonitoringResponse"));
      return withFreshness(server);
    }),
    sparks: snapshot.sparks?.map(withFreshness),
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
      (usage.disk_fresh_for_seconds ?? MonitoringPolicy.MinimumFreshSeconds) &&
    !usage.disk_error
  );
}
