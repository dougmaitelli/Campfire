import { RuntimeState } from "../src/contracts/domains";
import type { AuthenticatedSession } from "../src/contracts/auth";
import type { RuntimeStatus } from "../src/api/runtime";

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
