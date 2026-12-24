import {
  parseAuthState,
  type AuthenticatedSession,
  type AuthState,
  type PluginLoginProvider,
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

// A rejected sign-in is not an expired session. Do not trigger apiFetch’s
// session reload on a 401 from these signed-out endpoints.
function postSignIn(url: string, body: unknown) {
  return fetch(url, {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    ...jsonRequest(body),
    signal: AbortSignal.timeout(API_REQUEST_TIMEOUT_MS),
  });
}

export async function authenticate(
  credentials: Credentials,
  setup: boolean,
): Promise<AuthenticatedSession> {
  const response = await postSignIn(
    `/api/v1/auth/${setup ? "setup" : "login"}`,
    credentials,
  );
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

interface SignInOptions {
  stay_signed_in: boolean;
  inbox: boolean;
}

export interface SignInProvider {
  key: string;
  linked: boolean;
  requiresLink: boolean;
  name: string;
  issuer?: string;
  // Keep ordinary sign-in links native; POST actions run only on selection.
  startAction: (options: SignInOptions) => string | (() => Promise<void>);
  link: () => Promise<void>;
}

export function signInProviders(session: AuthState | null): SignInProvider[] {
  return (session?.login_providers ?? []).map((provider): SignInProvider => {
    const { id: key, linked } = provider;
    if ("revision" in provider) {
      return {
        key,
        linked,
        requiresLink: true,
        name: provider.name,
        issuer: provider.issuer,
        startAction: (options) => () => redirectToPlugin(provider, options),
        link: () => redirectToPlugin(provider, "link"),
      };
    }
    return {
      key,
      linked,
      requiresLink: false,
      // Preserve the compact button label for the built-in provider.
      name: "OIDC",
      startAction: ({ stay_signed_in, inbox }) =>
        stay_signed_in
          ? () => redirectToOIDC({ stay_signed_in, inbox })
          : `/api/v1/auth/oidc/start${inbox ? "?inbox=true" : ""}`,
      link: () => redirectToOIDC("link"),
    };
  });
}

export function providerCallbackError(action: "start" | "link") {
  const params = new URLSearchParams(window.location.search);
  const providerError = params.get("provider_error");
  if (providerError) return providerErrorMessage(providerError, action);
  const code = params.get("oidc_error");
  if (!code) return null;
  if (code === "recent_authentication_required")
    return i18n.t("accountMenu.linkRequiresRecentSignIn");
  if (action === "link")
    return i18n.t(
      "accountMenu.openidConnectFailedTheIdentityMayAlreadyBelongToAnother",
    );
  if (code === "email_required") return i18n.t("email.providerAddressRequired");
  if (code === "remembered_authentication_unavailable")
    return i18n.t("authenticationPage.rememberedAuthenticationUnavailable");
  return i18n.t(
    "authenticationPage.openidConnectSignInFailedPleaseTryAgainOrContact",
  );
}

function providerErrorMessage(code: string | null, action: "link" | "start") {
  switch (code) {
    case "recent_authentication_required":
      return i18n.t("authenticationPage.providerRequiresRecentSignIn");
    case "remembered_authentication_unavailable":
      return i18n.t("authenticationPage.rememberedAuthenticationUnavailable");
    default:
      return i18n.t(
        action === "link"
          ? "authenticationPage.providerLinkFailed"
          : "authenticationPage.providerSignInFailed",
      );
  }
}

async function redirectToOIDC(request: "link" | SignInOptions) {
  const response =
    request === "link"
      ? await apiFetch("/api/v1/auth/oidc/link", { method: "POST" })
      : await apiJSON("/api/v1/auth/oidc/start", request);
  await redirectToProvider(response, null);
}

export class ProviderChangedError extends Error {}

async function redirectToPlugin(
  { id, issuer, revision }: PluginLoginProvider,
  request: "link" | SignInOptions,
): Promise<void> {
  const base = `/api/v1/auth/plugins/${encodeURIComponent(id)}`;
  try {
    const response =
      request === "link"
        ? await apiJSON(`${base}/link`, { revision })
        : await postSignIn(`${base}/start`, { revision, ...request });
    await redirectToProvider(response, issuer);
  } catch (cause) {
    if (
      cause instanceof APIError &&
      ((cause.status === 409 && cause.code === "plugin.conflict") ||
        (cause.status === 404 && cause.code === "plugin.not_found"))
    )
      throw new ProviderChangedError(
        i18n.t("authenticationPage.providerChanged"),
        { cause },
      );
    const code =
      cause instanceof APIError ? cause.code?.replace(/^auth\./, "") : null;
    throw new Error(
      providerErrorMessage(code ?? null, request === "link" ? "link" : "start"),
      { cause },
    );
  }
}
async function redirectToProvider(response: Response, issuer: string | null) {
  const { url } = await readJSON<{ url: string }>(response);
  if (issuer !== null) {
    // A package may have changed while the page was open. Only navigate
    // to the HTTPS origin the user saw when choosing this provider.
    const target = new URL(url);
    if (
      target.protocol !== "https:" ||
      target.origin !== new URL(issuer).origin
    )
      throw new Error(i18n.t("auth.unexpectedAuthenticationResponse"));
  }
  window.location.assign(url);
}
