import { apiDelete, apiFetch, readJSONArray } from "./client";

export interface LoginSession {
  id: string;
  user_agent: string;
  created_at: number;
  last_seen_at: number;
  expires_at: number;
  current: boolean;
}

export async function listSessions(
  signal?: AbortSignal,
): Promise<LoginSession[]> {
  return readJSONArray<LoginSession>(
    await apiFetch("/api/v1/auth/sessions", { ...(signal ? { signal } : {}) }),
  );
}

export async function revokeSession(id?: string): Promise<void> {
  const path =
    id === undefined
      ? "/api/v1/auth/sessions"
      : `/api/v1/auth/sessions/${encodeURIComponent(id)}`;
  await apiDelete(path);
}
