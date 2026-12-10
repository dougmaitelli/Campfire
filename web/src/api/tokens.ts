import { apiDelete, apiFetch, apiJSON, readJSON } from "./client";
import { type PermissionDefinition, type PermissionID } from "./permissions";

export interface APIToken {
  id: number;
  name: string;
  prefix: string;
  allowed_ips?: string[];
  scopes: PermissionID[];
  created_at: number;
  expires_at: number;
  last_used_at: number;
}

export async function listTokens(signal: AbortSignal) {
  return readJSON<{
    tokens: APIToken[];
    scopes: PermissionID[];
    permissions: PermissionDefinition[];
  }>(await apiFetch("/api/v1/tokens", { signal }));
}
export async function createToken(
  name: string,
  days: number,
  scopes: PermissionID[],
  allowedIPs: string[],
) {
  return readJSON<{ token: APIToken; secret: string }>(
    await apiJSON(
      "/api/v1/tokens",
      {
        name,
        expires_in_days: days,
        scopes,
        ...(allowedIPs.length ? { allowed_ips: allowedIPs } : {}),
      },
      { method: "POST" },
    ),
  );
}
export async function revokeToken(id: number) {
  await apiDelete(`/api/v1/tokens/${id}`);
}
