import { isEnumValue } from "../utils/validation";
import { NetworkProtocol } from "../contracts/domains";
import i18n from "../i18n";
import { apiFetch, readJSON, apiJSON } from "./client";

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

function isSparkCapability(value: unknown): value is SparkCapability {
  if (
    typeof value !== "object" ||
    value === null ||
    !("id" in value) ||
    typeof value.id !== "string" ||
    !("state" in value)
  )
    return false;
  const supported =
    "supported_version" in value &&
    typeof value.supported_version === "number" &&
    Number.isSafeInteger(value.supported_version) &&
    value.supported_version > 0;
  const latest =
    "latest_version" in value &&
    typeof value.latest_version === "number" &&
    Number.isSafeInteger(value.latest_version) &&
    value.latest_version > 0;
  switch (value.state) {
    case "available":
      return supported;
    case "outdated":
      return supported && latest;
    case "unknown":
    case "unavailable":
      return latest;
    default:
      return false;
  }
}

export interface CreateSparkInput extends SparkSettings {
  name: string;
  description: string;
  disabled: boolean;
}

export function isSpark(value: unknown): value is Spark {
  return (
    typeof value === "object" &&
    value !== null &&
    "id" in value &&
    typeof value.id === "string" &&
    "name" in value &&
    typeof value.name === "string" &&
    "game_address" in value &&
    typeof value.game_address === "string" &&
    "cpu_limit" in value &&
    typeof value.cpu_limit === "number" &&
    Number.isFinite(value.cpu_limit) &&
    "memory_mb" in value &&
    Number.isSafeInteger(value.memory_mb) &&
    "disk_mb" in value &&
    Number.isSafeInteger(value.disk_mb) &&
    "port_allocations" in value &&
    Array.isArray(value.port_allocations) &&
    value.port_allocations.every(isAllocation) &&
    (!("configured_port_allocations" in value) ||
      (Array.isArray(value.configured_port_allocations) &&
        value.configured_port_allocations.every(isAllocation))) &&
    "description" in value &&
    typeof value.description === "string" &&
    "disabled" in value &&
    typeof value.disabled === "boolean" &&
    "connected" in value &&
    typeof value.connected === "boolean" &&
    (!("agent_version" in value) || typeof value.agent_version === "string") &&
    (!("latest_agent_version" in value) ||
      typeof value.latest_agent_version === "string") &&
    (!("agent_update_available" in value) ||
      typeof value.agent_update_available === "boolean") &&
    (!("simulated" in value) || typeof value.simulated === "boolean") &&
    (!("remote_update_supported" in value) ||
      typeof value.remote_update_supported === "boolean") &&
    (!("restart_policy_supported" in value) ||
      typeof value.restart_policy_supported === "boolean") &&
    (!("protocol" in value) ||
      (typeof value.protocol === "number" &&
        Number.isSafeInteger(value.protocol) &&
        value.protocol > 0)) &&
    (!("capabilities" in value) ||
      (Array.isArray(value.capabilities) &&
        value.capabilities.every(isSparkCapability))) &&
    "created_at" in value &&
    typeof value.created_at === "string" &&
    Number.isFinite(Date.parse(value.created_at))
  );
}

function isAllocation(value: unknown): value is PortAllocation {
  return (
    typeof value === "object" &&
    value !== null &&
    "bind_ip" in value &&
    typeof value.bind_ip === "string" &&
    "start" in value &&
    typeof value.start === "number" &&
    Number.isInteger(value.start) &&
    "end" in value &&
    typeof value.end === "number" &&
    Number.isInteger(value.end) &&
    "protocol" in value &&
    isEnumValue(NetworkProtocol, value.protocol)
  );
}

async function readResponse(response: Response): Promise<unknown> {
  return readJSON(response);
}

export async function listSparks(signal: AbortSignal): Promise<Spark[]> {
  const response = await apiFetch("/api/v1/sparks", { signal });
  const body = await readResponse(response);
  if (!Array.isArray(body) || !body.every(isSpark)) {
    throw new Error(i18n.t("sparks.unexpectedResponseWhileLoadingSparks"));
  }
  return body;
}

export async function createSpark(input: CreateSparkInput): Promise<Spark> {
  const response = await apiJSON("/api/v1/sparks", input, { method: "POST" });
  const body = await readResponse(response);
  if (!isSpark(body)) {
    throw new Error(i18n.t("sparks.unexpectedResponseWhileAddingTheSpark"));
  }
  return body;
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
  const body = await readResponse(response);
  if (!isSpark(body))
    throw new Error(i18n.t("sparks.unexpectedResponseWhileUpdatingTheSpark"));
  return body;
}

export async function deleteSpark(id: string): Promise<void> {
  const response = await apiFetch(`/api/v1/sparks/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
  if (!response.ok) await readResponse(response);
}

export interface SparkPruneResult {
  containers: number;
  images: number;
  volumes: number;
}

export async function pruneSpark(id: string): Promise<SparkPruneResult> {
  const result = await readJSON(
    await apiJSON(
      `/api/v1/sparks/${encodeURIComponent(id)}/prune`,
      {},
      {
        method: "POST",
        signal: AbortSignal.timeout(SPARK_PRUNE_REQUEST_TIMEOUT_MS),
      },
    ),
  );
  if (
    !result ||
    typeof result !== "object" ||
    !["containers", "images", "volumes"].every(
      (key) =>
        key in result &&
        Number.isSafeInteger(result[key as keyof typeof result]) &&
        Number(result[key as keyof typeof result]) >= 0,
    )
  )
    throw new Error(i18n.t("sparksPage.invalidPruneResult"));
  return result as SparkPruneResult;
}

export async function updateSparkClient(
  id: string,
  version: string,
  force = false,
): Promise<void> {
  await readJSON(
    await apiJSON(
      `/api/v1/sparks/${encodeURIComponent(id)}/update`,
      force ? { version, force: true } : { version },
      {
        method: "POST",
        signal: AbortSignal.timeout(SPARK_UPDATE_REQUEST_TIMEOUT_MS),
      },
    ),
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
  const body = await readResponse(
    await apiJSON(
      `/api/v1/sparks/${encodeURIComponent(id)}/enrollment`,
      {},
      { method: "POST" },
    ),
  );
  if (
    typeof body !== "object" ||
    body === null ||
    !("token" in body) ||
    typeof body.token !== "string" ||
    !("expires_at" in body) ||
    typeof body.expires_at !== "string" ||
    ("agent_url" in body && typeof body.agent_url !== "string") ||
    ("server_ca" in body &&
      (typeof body.server_ca !== "string" || body.server_ca.length > 65536))
  ) {
    throw new Error(i18n.t("sparks.unexpectedEnrollmentResponse"));
  }
  return {
    token: body.token,
    expires_at: body.expires_at,
    ...("agent_url" in body ? { agent_url: body.agent_url as string } : {}),
    ...("server_ca" in body ? { server_ca: body.server_ca as string } : {}),
  };
}
