import { RuntimeState } from "../src/contracts/domains";
import type { AuthenticatedSession } from "../src/contracts/auth";
import type { RuntimeStatus } from "../src/api/runtime";
import type { Server } from "../src/api/servers";

export function serverFixture(
  overrides: Pick<Server, "permissions" | "status"> & Partial<Server>,
): Server {
  return {
    id: "game",
    name: "Survival",
    description: "",
    spark_id: "node",
    ember_id: "ember",
    image: "game:latest",
    variables: {},
    cpu_limit: 1,
    memory_mb: 1024,
    disk_mb: 1024,
    ports: [],
    ember_hash: "hash",
    ember_update_available: false,
    owner_user_id: 1,
    spark_name: "Node",
    ember_name: "Game",
    game_address: "",
    created_at: "2026-10-25",
    ...overrides,
  };
}

export function runtimeStatus(
  overrides: Partial<RuntimeStatus> = {},
): RuntimeStatus {
  return {
    server_id: "server/one",
    state: RuntimeState.Stopped,
    ready: true,
    busy: false,
    file_system_busy: false,
    disk_quota_enforced: false,
    ...overrides,
  };
}

export const authenticatedSession: AuthenticatedSession = {
  authenticated: true,
  setup_required: false,
  local_login: true,
  oidc_enabled: false,
  oidc_linked: false,
  user_id: 2,
  username: "friend",
  name: "Friend",
  picture: "",
  role_id: 3,
  role: "User",
  admin: false,
  permissions: [],
  csrf_token: "csrf",
  expires_at: 2000000000,
};
