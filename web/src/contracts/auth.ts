import { Permission } from "./permissions";

interface ProviderOption {
  id: string;
  name: string;
  linked: boolean;
  auto_link_email: boolean;
}

export interface PluginLoginProvider extends ProviderOption {
  issuer: string;
  revision: string;
}

export type LoginProvider =
  (ProviderOption & { id: "oidc" }) | PluginLoginProvider;

interface LoginOptions {
  login_providers?: LoginProvider[];
  local_login: boolean;
}

interface SessionIdentity {
  user_id: number;
  username: string;
  name: string;
  picture: string | null;
  role_id: number;
  role: string;
  admin: boolean;
  permissions: Permission[];
  csrf_token: string;
  expires_at: number;
  language?: string;
  version?: string;
  view_as?: {
    admin_user_id: number;
    admin_username: string;
    admin_name: string;
  };
  view_as_ended?: boolean;
}

export interface AuthenticatedSession extends LoginOptions, SessionIdentity {
  authenticated: true;
  setup_required: false;
}

type SignedOutSession = LoginOptions & {
  authenticated: false;
  setup_required: boolean;
} & { [K in keyof SessionIdentity]?: never };

export type AuthState = AuthenticatedSession | SignedOutSession;

const permissions = new Set<string>(Object.values(Permission));

function isProviderIssuer(issuer: string) {
  try {
    const url = new URL(issuer);
    // Browser URL parsers disagree on malformed IDNA labels. Plugin issuers
    // exclude all such labels, even when a parser accepts them.
    return (
      url.protocol === "https:" &&
      !url.username &&
      !url.password &&
      !url.port &&
      !/(^|\.)xn--/.test(url.hostname)
    );
  } catch {
    return false;
  }
}

function parseLoginProvider(
  value: unknown,
  authenticated: boolean,
): LoginProvider | null {
  if (!value || typeof value !== "object") return null;
  const { id, name, linked, auto_link_email, issuer, revision } =
    value as Record<string, unknown>;
  if (
    typeof id !== "string" ||
    typeof name !== "string" ||
    !name.trim() ||
    typeof linked !== "boolean" ||
    typeof auto_link_email !== "boolean"
  )
    return null;
  const option = {
    name,
    linked: authenticated && linked,
    auto_link_email: authenticated && auto_link_email,
  };
  if (id === "oidc") {
    return issuer === undefined && revision === undefined
      ? { id, ...option }
      : null;
  }
  // Only a complete, revision-bound plugin choice can start an external redirect.
  if (
    !/^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$/.test(id) ||
    typeof issuer !== "string" ||
    !isProviderIssuer(issuer) ||
    typeof revision !== "string" ||
    !revision ||
    auto_link_email
  )
    return null;
  return { id, ...option, issuer, revision };
}

function hasLoginOptions(
  value: unknown,
): value is Omit<LoginOptions, "login_providers"> & Record<string, unknown> {
  return (
    typeof value === "object" &&
    value !== null &&
    "local_login" in value &&
    typeof value.local_login === "boolean"
  );
}

function positiveInteger(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0;
}

// Check the effective principal and credentials; display metadata follows the panel contract.
function isAuthenticatedSession(
  value: LoginOptions & Record<string, unknown>,
): value is AuthenticatedSession & Record<string, unknown> {
  const preview = value.view_as;
  return (
    value.authenticated === true &&
    value.setup_required === false &&
    positiveInteger(value.user_id) &&
    typeof value.username === "string" &&
    value.username.length > 0 &&
    positiveInteger(value.role_id) &&
    typeof value.admin === "boolean" &&
    Array.isArray(value.permissions) &&
    value.permissions.every(
      (id: unknown) => typeof id === "string" && permissions.has(id),
    ) &&
    typeof value.csrf_token === "string" &&
    value.csrf_token.trim().length > 0 &&
    positiveInteger(value.expires_at) &&
    (preview === undefined ||
      (typeof preview === "object" &&
        preview !== null &&
        "admin_user_id" in preview &&
        positiveInteger(preview.admin_user_id) &&
        "admin_username" in preview &&
        typeof preview.admin_username === "string"))
  );
}

// Both login and session discovery return this envelope. Project the signed-out
// variant explicitly: no stale identity, grant or token may survive sign-out.
export function parseAuthState(value: unknown): AuthState | null {
  if (!hasLoginOptions(value)) return null;
  // Discard malformed optional choices without blocking local recovery.
  const { login_providers, ...session } = value;
  const providers = Array.isArray(login_providers)
    ? login_providers
        .map((entry: unknown) =>
          parseLoginProvider(entry, session.authenticated === true),
        )
        .filter((entry) => entry !== null)
    : [];
  const choices = providers.length ? { login_providers: providers } : {};
  if (isAuthenticatedSession(session)) return { ...session, ...choices };
  if (
    session.authenticated !== false ||
    typeof session.setup_required !== "boolean"
  )
    return null;
  return {
    authenticated: false,
    setup_required: session.setup_required,
    local_login: session.local_login,
    ...choices,
  };
}
