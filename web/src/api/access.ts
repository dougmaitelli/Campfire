import type { PermissionID } from "./permissions";
import type { RoleScope } from "../contracts/domains";
import i18n from "../i18n";
import {
  apiDelete,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
  APIError,
  API_READ_TIMEOUT_MS,
} from "./client";
import type { Spark } from "./sparks";
import type { Ember } from "./embers";
import type { ServerConfiguration } from "./servers";

export interface Role {
  id: number;
  name: string;
  scope: RoleScope;
  builtin: boolean;
  permissions: PermissionID[];
}

export interface User {
  language: string;
  oidc_name_managed: boolean;
  oidc_email_managed: boolean;
  deleted_at: string | null;
  id: number;
  username: string;
  name: string;
  picture: string;
  email: string;
  role_id: number;
  role: Pick<Role, "id" | "name" | "scope" | "builtin">;
  disabled: boolean;
  created_at: number;
}

export interface UserInput {
  name: string;
  email: string;
  username: string;
  password: string;
  role_id: number;
  disabled: boolean;
}

export interface ServerAccess {
  grants: AccessGrant[];
  subject_roles: Role[];
  subject_users: AccessUser[];
  owner: User | null;
  members: {
    user_id: number;
    username: string;
    role_id: number;
    role: string;
  }[];
  roles: Role[];
}

export interface AccessUser {
  id: number;
  username: string;
  name: string;
}

interface SparkAccess {
  grants: AccessGrant[];
  subject_roles: Role[];
  subject_users: AccessUser[];
}

export interface AccessGrant {
  id: number;
  user_id: number | null;
  username: string;
  role_id: number | null;
  role_name: string;
  access_role_id: number;
  access_role: string;
}

export async function readSparkAccess(
  sparkID: string,
  signal: AbortSignal,
): Promise<SparkAccess> {
  return readSparkAccessOptions(
    `/api/v1/sparks/${encodeURIComponent(sparkID)}/access`,
    signal,
  );
}

export function sparkAccessOptions(signal: AbortSignal): Promise<SparkAccess> {
  return readSparkAccessOptions("/api/v1/sparks/access-options", signal);
}

async function readSparkAccessOptions(
  endpoint: string,
  signal: AbortSignal,
): Promise<SparkAccess> {
  return readJSON<SparkAccess>(
    await apiFetch(endpoint, {
      signal,
    }),
  );
}

export type DraftGrant = AccessGrant & {
  // Only edits of persisted rows need a baseline. Never infer intent from a
  // difference between an untouched draft and another administrator's write.
  originalAccessRoleID?: number;
  removalNeedsReview?: boolean;
};
export type GrantSaved = (grant: AccessGrant, id: number | null) => void;

class GrantReviewRequired extends Error {
  constructor(options?: ErrorOptions) {
    super(i18n.t("accessGrantFields.reviewChanges"), options);
  }
}

function isHiddenResource(cause: APIError) {
  return (
    cause.status === 404 &&
    (cause.code === "server.not_found" || cause.code === "spark.not_found")
  );
}

export function requiresGrantReview(cause: unknown) {
  return (
    cause instanceof GrantReviewRequired ||
    (cause instanceof APIError &&
      (cause.status === 403 || isHiddenResource(cause)))
  );
}

function accessResponseError(status: number, signal?: AbortSignal) {
  return (cause: unknown): never => {
    signal?.throwIfAborted();
    // Preserve visibility signals. Only a known missing access record is retryable.
    if (status === 404) {
      if (
        cause instanceof APIError &&
        (cause.code === "access.not_found" || isHiddenResource(cause))
      )
        throw cause;
      throw new GrantReviewRequired({ cause });
    }
    if (status === 403 && !(cause instanceof APIError))
      throw new APIError(i18n.t("accessGrantFields.reviewChanges"), status);
    throw cause;
  };
}

// A lost response, timeout or server error can follow a committed write.
async function expectAccessWrite(
  request: Promise<Response>,
  expectedStatus: number,
  signal?: AbortSignal,
) {
  const response = await request.catch((cause: unknown) => {
    signal?.throwIfAborted();
    throw new GrantReviewRequired({ cause });
  });
  const { status } = response;
  if (status === expectedStatus) return response;
  // Preserve API errors for definite rejections, including authorization codes.
  if (status >= 400 && status < 500 && ![408, 409, 412].includes(status))
    return expectStatus(response, expectedStatus).catch(
      accessResponseError(status, signal),
    );
  signal?.throwIfAborted();
  throw new GrantReviewRequired();
}

export async function saveAccessGrants(
  endpoint: string,
  grants: DraftGrant[],
  removedGrants: DraftGrant[],
  signal?: AbortSignal,
  onGrantSaved?: GrantSaved,
): Promise<void> {
  signal?.throwIfAborted();
  const deadline = AbortSignal.timeout(API_READ_TIMEOUT_MS);
  const response = await apiFetch(endpoint, {
    signal: signal ? AbortSignal.any([signal, deadline]) : deadline,
  });
  const { grants: current } = await readJSON<{ grants: AccessGrant[] }>(
    response,
  ).catch(accessResponseError(response.status, signal));
  const sameSubject = (a: AccessGrant, b: AccessGrant) =>
    a.role_id === null && b.role_id === null
      ? a.username.toLowerCase() === b.username.toLowerCase()
      : a.role_id !== null && a.role_id === b.role_id;
  signal?.throwIfAborted();
  const pending = grants.filter((grant) => {
    const match = current.find((item) => sameSubject(item, grant));
    if (grant.id) {
      if (grant.id !== match?.id) throw new GrantReviewRequired();
      const original = grant.originalAccessRoleID;
      if (original === undefined || original === grant.access_role_id)
        return false;
      if (match.access_role_id !== original) throw new GrantReviewRequired();
      return true;
    }
    if (match?.access_role_id === grant.access_role_id) return false;
    if (grant.removalNeedsReview || match) throw new GrantReviewRequired();
    return true;
  });
  const removals = removedGrants.filter((grant) => {
    const match = current.find((item) => item.id === grant.id);
    if (!match) return false;
    const level = grant.originalAccessRoleID ?? grant.access_role_id;
    if (match.access_role_id !== level) throw new GrantReviewRequired();
    return true;
  });
  for (const grant of pending) {
    signal?.throwIfAborted();
    if (grant.id) {
      await expectAccessWrite(
        apiJSON(
          `${endpoint}/grants/${grant.id}`,
          { access_role_id: grant.access_role_id },
          {
            method: "PUT",
            headers: { "If-Match": `"${grant.originalAccessRoleID}"` },
          },
        ),
        204,
        signal,
      );
      signal?.throwIfAborted();
      onGrantSaved?.(grant, grant.id);
      continue;
    }
    const saved = await expectAccessWrite(
      apiJSON(`${endpoint}/grants`, {
        ...(grant.role_id === null
          ? { username: grant.username }
          : { role_id: grant.role_id }),
        access_role_id: grant.access_role_id,
      }),
      204,
      signal,
    );
    signal?.throwIfAborted();
    // A later GET can already contain another writer's identical replacement.
    // Only the create response identifies the row we actually saved.
    const header = saved.headers.get("Campfire-Grant-ID");
    const id = Number(header);
    onGrantSaved?.(
      grant,
      Number.isSafeInteger(id) && id > 0 && String(id) === header ? id : null,
    );
  }
  for (const grant of removals) {
    signal?.throwIfAborted();
    const level = grant.originalAccessRoleID ?? grant.access_role_id;
    await expectAccessWrite(
      apiFetch(`${endpoint}/grants/${grant.id}`, {
        method: "DELETE",
        headers: { "If-Match": `"${level}"` },
      }),
      204,
      signal,
    );
  }
}

export interface ServerOptions {
  s3_available: boolean;
  sparks: Spark[];
  embers: Ember[];
  ember_configuration?: ServerConfiguration;
  ember_managed_changes?: number;
}

export async function listUsers(signal: AbortSignal): Promise<User[]> {
  return readJSONArray<User>(await apiFetch("/api/v1/users", { signal }));
}
export async function saveUser(
  input: UserInput,
  original?: User | null,
): Promise<User | null> {
  const changes: Partial<Omit<UserInput, "username">> = {};
  if (original) {
    if (input.name !== original.name) changes.name = input.name;
    if (input.email !== original.email) changes.email = input.email;
    if (input.role_id !== original.role_id) changes.role_id = input.role_id;
    if (input.disabled !== original.disabled) changes.disabled = input.disabled;
    if (input.password) changes.password = input.password;
    if (Object.keys(changes).length === 0) return null;
  }
  return readJSON<User>(
    await apiJSON(
      original ? `/api/v1/users/${original.id}` : "/api/v1/users",
      original ? changes : input,
      { method: original ? "PATCH" : "POST" },
    ),
  );
}
export async function deleteUser(userID: number): Promise<void> {
  await apiDelete(`/api/v1/users/${userID}`);
}

export async function listRoles(signal: AbortSignal): Promise<Role[]> {
  return readJSONArray<Role>(await apiFetch("/api/v1/roles", { signal }));
}
export async function saveRole(
  input: Pick<Role, "name" | "scope" | "permissions">,
  roleID?: number,
): Promise<Role> {
  return readJSON<Role>(
    await apiJSON(roleID ? `/api/v1/roles/${roleID}` : "/api/v1/roles", input, {
      method: roleID ? "PUT" : "POST",
    }),
  );
}
export async function deleteRole(roleID: number): Promise<void> {
  await apiDelete(`/api/v1/roles/${roleID}`);
}

export async function serverOptions(
  signal: AbortSignal,
  serverID?: string,
): Promise<ServerOptions> {
  const body = await readJSON<ServerOptions>(
    await apiFetch(
      serverID
        ? `/api/v1/servers/${encodeURIComponent(serverID)}/editor`
        : "/api/v1/provisioning",
      { signal },
    ),
  );
  if (serverID !== undefined && !body.ember_configuration)
    throw new Error(i18n.t("access.unexpectedServerOptionsResponse"));
  return body;
}
export async function readServerAccess(
  serverID: string,
  signal: AbortSignal,
): Promise<ServerAccess> {
  return readJSON<ServerAccess>(
    await apiFetch(`/api/v1/servers/${encodeURIComponent(serverID)}/access`, {
      signal,
    }),
  );
}
export async function serverAccessOptions(
  signal: AbortSignal,
): Promise<ServerAccess> {
  return readJSON<ServerAccess>(
    await apiFetch("/api/v1/provisioning/access", { signal }),
  );
}

export async function transferOwner(
  serverID: string,
  userID: number,
): Promise<ServerAccess> {
  // Panel commits the transfer before reading back access. A failed read
  // cannot establish that the previous owner still owns the server.
  const response = await expectAccessWrite(
    apiJSON(
      `/api/v1/servers/${encodeURIComponent(serverID)}/owner`,
      { user_id: userID },
      { method: "PUT" },
    ),
    200,
  );
  const access = await readJSON<ServerAccess | null>(response).catch(
    (cause: unknown) => {
      throw new GrantReviewRequired({ cause });
    },
  );
  if (
    access?.owner?.id !== userID ||
    !Array.isArray(access.grants) ||
    !Array.isArray(access.roles) ||
    !Array.isArray(access.subject_users) ||
    !Array.isArray(access.subject_roles)
  )
    throw new GrantReviewRequired();
  return access;
}
