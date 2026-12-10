import type { NetworkProtocol } from "../contracts/domains";
import i18n from "../i18n";
import {
  apiDelete,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";

const SPARK_UPDATE_REQUEST_TIMEOUT_MS = 330000;
const SPARK_PRUNE_REQUEST_TIMEOUT_MS = 330000;

export interface PortAllocation {
  bind_ip: string;
  start: number;
  end: number;
  protocol: NetworkProtocol;
}

export interface SparkSettings {
  game_address: string;
  cpu_limit: number;
  memory_mb: number;
  disk_mb: number;
  port_allocations: PortAllocation[];
}

export interface Spark extends SparkSettings {
  configured_port_allocations?: PortAllocation[];
  id: string;
  name: string;
  description: string;
  disabled: boolean;
  connected: boolean;
  agent_version?: string;
  latest_agent_version?: string;
  agent_update_available?: boolean;
  simulated?: boolean;
  remote_update_supported?: boolean;
  restart_policy_supported?: boolean;
  protocol?: number;
  capabilities?: SparkCapability[];
  created_at: string;
}

export interface SparkCapability {
  id: string;
  state: "available" | "outdated" | "unavailable" | "unknown";
  supported_version?: number;
  latest_version?: number;
}

export function supportsCapability(spark: Spark, id: string) {
  return (
    spark.capabilities?.some(
      (entry) => entry.id === id && entry.state === "available",
    ) ?? false
  );
}

export interface CreateSparkInput extends SparkSettings {
  name: string;
  description: string;
  disabled: boolean;
}

export async function listSparks(signal: AbortSignal): Promise<Spark[]> {
  const response = await apiFetch("/api/v1/sparks", { signal });
  return readJSONArray<Spark>(response);
}

export async function createSpark(input: CreateSparkInput): Promise<Spark> {
  const response = await apiJSON("/api/v1/sparks", input, { method: "POST" });
  return readJSON<Spark>(response);
}

export async function updateSpark(
  id: string,
  input: Partial<CreateSparkInput>,
): Promise<Spark> {
  const response = await apiJSON(
    `/api/v1/sparks/${encodeURIComponent(id)}`,
    input,
    { method: "PATCH" },
  );
  return readJSON<Spark>(response);
}

export async function deleteSpark(id: string): Promise<void> {
  await apiDelete(`/api/v1/sparks/${encodeURIComponent(id)}`);
}

export interface SparkPruneResult {
  containers: number;
  images: number;
  volumes: number;
}

export async function pruneSpark(id: string): Promise<SparkPruneResult> {
  return readJSON<SparkPruneResult>(
    await apiJSON(
      `/api/v1/sparks/${encodeURIComponent(id)}/prune`,
      {},
      {
        method: "POST",
        signal: AbortSignal.timeout(SPARK_PRUNE_REQUEST_TIMEOUT_MS),
      },
    ),
  );
}

export async function updateSparkClient(
  id: string,
  version: string,
  force = false,
): Promise<void> {
  const response = await apiJSON(
    `/api/v1/sparks/${encodeURIComponent(id)}/update`,
    force ? { version, force: true } : { version },
    {
      method: "POST",
      signal: AbortSignal.timeout(SPARK_UPDATE_REQUEST_TIMEOUT_MS),
    },
  );
  const receipt = await readJSON<{ version: string } | null>(
    await expectStatus(response, 202),
  );
  if (receipt?.version !== version)
    throw new Error(
      i18n.t("sparkDetailsDrawer.unexpectedSparkDetailsResponse"),
    );
}

export interface SparkEnrollment {
  token: string;
  expires_at: string;
  agent_url?: string;
  server_ca?: string;
}

export async function createSparkEnrollment(
  id: string,
): Promise<SparkEnrollment> {
  return readJSON<SparkEnrollment>(
    await apiJSON(
      `/api/v1/sparks/${encodeURIComponent(id)}/enrollment`,
      {},
      { method: "POST" },
    ),
  );
}
