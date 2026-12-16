import type { PermissionID } from "./permissions";
import type {
  NetworkProtocol,
  RestartPolicy,
  RuntimeState,
  VariableType,
} from "../contracts/domains";
import i18n from "../i18n";
import {
  API_REQUEST_TIMEOUT_MS,
  apiDelete,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";

export interface ServerPort {
  bind_ip: string;
  host_port: number;
  container_port: number;
  protocol: NetworkProtocol;
}
export interface ServerConfiguration {
  restart_policy?: RestartPolicy;
  game_address?: string;
  game_integration?: boolean;
  name: string;
  description: string;
  spark_id: string;
  ember_id: string;
  image: string;
  startup_command?: string;
  startup_override?: string | undefined;
  variables: Record<string, string>;
  cpu_limit: number;
  memory_mb: number;
  disk_mb: number;
  ports: ServerPort[];
}
export interface Server extends ServerConfiguration {
  savedata_available?: boolean;
  ember_hash: string;
  deployment_revision: string;
  ember_update_available: boolean;
  ember_review_required?: boolean;
  deployment_sync_required?: boolean;
  id: string;
  owner_user_id: number;
  permissions: PermissionID[];
  can_manage_access?: boolean;
  spark_name: string;
  console_commands?: boolean;
  ember_name: string;
  ember_art_url?: string;
  game_address: string;
  game_address_default?: string;
  game_address_port?: number;
  port_descriptions?: Record<string, string>;
  variable_types?: Record<string, VariableType>;
  status: RuntimeState;
  created_at: string;
}

export function serverNeedsEmberReview(
  server: Server | null | undefined,
): boolean {
  return (
    server?.ember_review_required ?? server?.ember_update_available ?? false
  );
}
async function readServer(response: Response, id?: string): Promise<Server> {
  const server = await readJSON<Server>(response);
  if (id !== undefined && server.id !== id)
    throw new Error(i18n.t("servers.unexpectedServerResponse"));
  return server;
}
export async function getServer(
  id: string,
  signal: AbortSignal,
): Promise<Server> {
  return readServer(
    await apiFetch(`/api/v1/servers/${encodeURIComponent(id)}`, { signal }),
    id,
  );
}
export async function listServers(signal: AbortSignal): Promise<Server[]> {
  return readJSONArray<Server>(await apiFetch("/api/v1/servers", { signal }));
}
export async function saveServer(
  input: ServerConfiguration,
  id?: string,
  backupToken?: string,
  allocatePortMappings: number[] = [],
): Promise<Server> {
  return readServer(
    await apiJSON(
      id ? `/api/v1/servers/${encodeURIComponent(id)}` : "/api/v1/servers",
      id
        ? input
        : {
            ...input,
            ...(backupToken && { backup_token: backupToken }),
            ...(allocatePortMappings.length > 0 && {
              allocate_port_mappings: allocatePortMappings,
            }),
          },
      { method: id ? "PUT" : "POST" },
    ),
    id,
  );
}
export async function deleteServer(id: string): Promise<void> {
  await apiDelete(`/api/v1/servers/${encodeURIComponent(id)}`);
}
export async function applyServerEmber(
  id: string,
  expectedEmberID: string,
  input: ServerConfiguration,
  expectedEmberRevision?: string,
): Promise<Server> {
  return readServer(
    await apiJSON(
      `/api/v1/servers/${encodeURIComponent(id)}/ember`,
      {
        ...input,
        expected_ember_id: expectedEmberID,
        expected_ember_revision: expectedEmberRevision,
      },
      { method: "POST", signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS) },
    ),
    id,
  );
}
export async function syncServerConfiguration(
  id: string,
  signal: AbortSignal,
): Promise<void> {
  const response = await apiJSON(
    `/api/v1/servers/${encodeURIComponent(id)}/configuration`,
    {},
    { method: "POST", signal },
  );
  const receipt = await readJSON<{
    server_id: string;
    revision: string;
  } | null>(await expectStatus(response, 200));
  if (
    receipt?.server_id !== id ||
    typeof receipt.revision !== "string" ||
    !receipt.revision
  )
    throw new Error(i18n.t("servers.unexpectedServerResponse"));
}
