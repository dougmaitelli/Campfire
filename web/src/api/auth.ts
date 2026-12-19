import {
  parseAuthState,
  type AuthenticatedSession,
  type AuthState,
} from "../contracts/auth";
export type { AuthState } from "../contracts/auth";
import { StorageKey } from "../config/browser";
import i18n from "../i18n";
import { randomUUID } from "../utils/randomUUID";
import { unsubscribeOnLogout } from "./devicePush";
import {
  APIError,
  apiDelete,
  apiFetch,
  apiHeaders,
  apiJSON,
  expectStatus,
  readJSON,
  API_REQUEST_TIMEOUT_MS,
  jsonRequest,
} from "./client";

export interface Credentials {
  username: string;
  password: string;
  email?: string;
  setup_token?: string;
  code?: string;
  stay_signed_in?: boolean;
}

export async function readSession(signal: AbortSignal): Promise<AuthState> {
  const body = await readJSON(
    await fetch("/api/v1/auth/session", {
      headers: apiHeaders(),
      credentials: "same-origin",
      cache: "no-store",
      signal,
    }),
  );
  const session = parseAuthState(body);
  if (!session)
    throw new Error(i18n.t("auth.unexpectedAuthenticationResponse"));
  return session;
}

export class MFAChallengeError extends Error {}

export async function authenticate(
  credentials: Credentials,
  setup: boolean,
): Promise<AuthenticatedSession> {
  const response = await fetch(`/api/v1/auth/${setup ? "setup" : "login"}`, {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    ...jsonRequest(credentials),
    signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS),
  });
  let body: unknown;
  try {
    body = await readJSON(response);
  } catch (cause) {
    if (
      cause instanceof APIError &&
      cause.status === 401 &&
      cause.code === "auth.mfa_required"
    )
      throw new MFAChallengeError(i18n.t("mfa.codePrompt"));
    throw cause;
  }
  const session = parseAuthState(body);
  if (!session?.authenticated)
    throw new Error(i18n.t("auth.unexpectedAuthenticationResponse"));
  return session;
}

export async function logout(): Promise<void> {
  const loggedOut = endSession();
  await Promise.all([loggedOut, unsubscribeOnLogout(loggedOut)]);
}

async function endSession(): Promise<void> {
  const response = await apiFetch("/api/v1/auth/logout", { method: "POST" });
  if (response.status !== 401) await expectStatus(response, 204);
}

async function changeViewAs(userID?: number): Promise<void> {
  const endpoint = "/api/v1/auth/view-as";
  if (userID === undefined) await apiDelete(endpoint);
  else await expectStatus(await apiJSON(endpoint, { user_id: userID }), 204);
  try {
    localStorage.setItem(StorageKey.ViewAsChanged, randomUUID());
  } catch {
    // The session-bound cookie also applies when browser storage is unavailable.
  }
  window.location.replace("/#dashboard");
  window.location.reload();
}

export function startViewAs(userID: number): Promise<void> {
  return changeViewAs(userID);
}

export function stopViewAs(): Promise<void> {
  return changeViewAs();
}

export async function linkOIDC(): Promise<void> {
  const body = await readJSON<{ url: string }>(
    await apiFetch("/api/v1/auth/oidc/link", { method: "POST" }),
  );
  window.location.assign(body.url);
}

export async function startRememberedOIDC(inbox: boolean): Promise<void> {
  const body = await readJSON<{ url: string }>(
    await apiJSON("/api/v1/auth/oidc/start", { stay_signed_in: true, inbox }),
  );
  window.location.assign(body.url);
}
