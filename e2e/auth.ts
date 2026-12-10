import type { APIResponse } from "@playwright/test";
import {
  parseAuthState,
  type AuthenticatedSession,
} from "../web/src/contracts/auth";

export async function readAuthenticatedSession(
  response: Pick<APIResponse, "ok" | "status" | "json">,
): Promise<AuthenticatedSession> {
  if (!response.ok()) {
    throw new Error(`Session request failed with HTTP ${response.status()}`);
  }
  const session = parseAuthState(await response.json());
  if (!session?.authenticated) {
    throw new Error("Expected an authenticated session with a CSRF token");
  }
  return session;
}
