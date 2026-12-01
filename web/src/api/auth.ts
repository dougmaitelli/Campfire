import { type PermissionID, isPermissionID } from "./permissions";
import { StorageKey } from "../config/browser";
import i18n from "../i18n";
import {
  apiFetch,
  apiHeaders,
  readJSON,
  API_REQUEST_TIMEOUT_MS,
  jsonRequest,
} from "./client";

export interface AuthState {
  language?: string;
  oidc_auto_link_email?: boolean;
  version?: string;
  authenticated: boolean;
  setup_required: boolean;
  local_login?: boolean;
  oidc_enabled?: boolean;
  oidc_linked?: boolean;
  username?: string;
  name?: string;
  picture?: string;
  user_id?: number;
  role_id?: number;
  role?: string;
  admin?: boolean;
  permissions?: PermissionID[];
  csrf_token?: string;
  expires_at?: number;
  view_as?: {
    admin_user_id: number;
    admin_username: string;
    admin_name: string;
  };
  view_as_ended?: boolean;
}

export interface Credentials {
  username: string;
  password: string;
  email?: string;
  setup_token?: string;
  code?: string;
}

function isAuthState(value: unknown): value is AuthState {
  return (
    typeof value === "object" &&
    value !== null &&
    "authenticated" in value &&
    typeof value.authenticated === "boolean" &&
    "setup_required" in value &&
    typeof value.setup_required === "boolean" &&
    "local_login" in value &&
    typeof value.local_login === "boolean" &&
    "oidc_enabled" in value &&
    typeof value.oidc_enabled === "boolean" &&
    (!("oidc_auto_link_email" in value) ||
      typeof value.oidc_auto_link_email === "boolean") &&
    (!("version" in value) || typeof value.version === "string") &&
    (!("oidc_linked" in value) || typeof value.oidc_linked === "boolean") &&
    (!("name" in value) || typeof value.name === "string") &&
    (!("language" in value) || typeof value.language === "string") &&
    (!("picture" in value) || typeof value.picture === "string") &&
    (!("view_as_ended" in value) || typeof value.view_as_ended === "boolean") &&
    (!("view_as" in value) ||
      (typeof value.view_as === "object" &&
        value.view_as !== null &&
        "admin_user_id" in value.view_as &&
        typeof value.view_as.admin_user_id === "number" &&
        "admin_username" in value.view_as &&
        typeof value.view_as.admin_username === "string" &&
        "admin_name" in value.view_as &&
        typeof value.view_as.admin_name === "string")) &&
    (!value.authenticated ||
      ("username" in value &&
        typeof value.username === "string" &&
        "user_id" in value &&
        typeof value.user_id === "number" &&
        Number.isSafeInteger(value.user_id) &&
        value.user_id > 0 &&
        "role_id" in value &&
        typeof value.role_id === "number" &&
        Number.isSafeInteger(value.role_id) &&
        "role" in value &&
        typeof value.role === "string" &&
        "admin" in value &&
        typeof value.admin === "boolean" &&
        "permissions" in value &&
        Array.isArray(value.permissions) &&
        value.permissions.every(isPermissionID) &&
        "csrf_token" in value &&
        typeof value.csrf_token === "string" &&
        "expires_at" in value &&
        typeof value.expires_at === "number" &&
        Number.isSafeInteger(value.expires_at)))
  );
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
  if (!isAuthState(body))
    throw new Error(i18n.t("auth.unexpectedAuthenticationResponse"));
  return body;
}

export class MFAChallengeError extends Error {}

export async function authenticate(
  credentials: Credentials,
  setup: boolean,
): Promise<AuthState> {
  const response = await fetch(`/api/v1/auth/${setup ? "setup" : "login"}`, {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    ...jsonRequest(credentials),
    signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS),
  });
  if (response.status === 401) {
    const challenge: unknown = await response.clone().json();
    if (
      typeof challenge === "object" &&
      challenge !== null &&
      "two_factor_required" in challenge &&
      challenge.two_factor_required === true
    )
      throw new MFAChallengeError(i18n.t("mfa.codePrompt"));
  }
  const body = await readJSON(response);
  if (!isAuthState(body) || !body.authenticated)
    throw new Error(i18n.t("auth.unexpectedAuthenticationResponse"));
  return body;
}

export async function logout(): Promise<void> {
  const response = await apiFetch("/api/v1/auth/logout", { method: "POST" });
  if (response.status !== 204 && response.status !== 401)
    await readJSON(response);
}

async function changeViewAs(userID?: number): Promise<void> {
  const response = await apiFetch("/api/v1/auth/view-as", {
    method: userID === undefined ? "DELETE" : "POST",
    ...(userID === undefined ? {} : jsonRequest({ user_id: userID })),
  });
  if (response.status !== 204) await readJSON(response);
  try {
    localStorage.setItem(StorageKey.ViewAsChanged, crypto.randomUUID());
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
  const body = await readJSON(
    await apiFetch("/api/v1/auth/oidc/link", { method: "POST" }),
  );
  if (
    typeof body !== "object" ||
    body === null ||
    !("url" in body) ||
    typeof body.url !== "string"
  )
    throw new Error(i18n.t("auth.unexpectedOpenIDConnectResponse"));
  window.location.assign(body.url);
}
