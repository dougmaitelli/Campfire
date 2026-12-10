import { Permission } from "./permissions";

interface LoginOptions {
  local_login: boolean;
  oidc_enabled: boolean;
  oidc_linked: boolean;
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
  oidc_auto_link_email?: boolean;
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
  oidc_linked: false;
} & { [K in keyof SessionIdentity]?: never };

export type AuthState = AuthenticatedSession | SignedOutSession;

const permissions = new Set<string>(Object.values(Permission));

function hasLoginOptions(
  value: unknown,
): value is LoginOptions & Record<string, unknown> {
  return (
    typeof value === "object" &&
    value !== null &&
    "local_login" in value &&
    typeof value.local_login === "boolean" &&
    "oidc_enabled" in value &&
    typeof value.oidc_enabled === "boolean" &&
    "oidc_linked" in value &&
    typeof value.oidc_linked === "boolean"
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
    (value.oidc_auto_link_email === undefined ||
      typeof value.oidc_auto_link_email === "boolean") &&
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
  if (isAuthenticatedSession(value)) return value;
  if (
    value.authenticated !== false ||
    typeof value.setup_required !== "boolean" ||
    value.oidc_linked !== false
  )
    return null;
  return {
    authenticated: false,
    setup_required: value.setup_required,
    local_login: value.local_login,
    oidc_enabled: value.oidc_enabled,
    oidc_linked: false,
  };
}
