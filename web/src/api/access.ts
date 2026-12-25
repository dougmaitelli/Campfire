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

export async function saveAccessGrants(
  endpoint: string,
  grants: AccessGrant[],
  removedIDs: number[],
  signal?: AbortSignal,
): Promise<void> {
  signal?.throwIfAborted();
  const deadline = AbortSignal.timeout(API_READ_TIMEOUT_MS);
  const response = await apiFetch(endpoint, {
    signal: signal ? AbortSignal.any([signal, deadline]) : deadline,
  });
  const { grants: current } = await readJSON<{ grants: AccessGrant[] }>(
    response,
  );
  const sameSubject = (a: AccessGrant, b: AccessGrant) =>
    a.role_id === null && b.role_id === null
      ? a.username.toLowerCase() === b.username.toLowerCase()
      : a.role_id !== null && a.role_id === b.role_id;
  for (const grant of grants) {
    signal?.throwIfAborted();
    if (
      current.some(
        (item) =>
          sameSubject(item, grant) &&
          item.access_role_id === grant.access_role_id,
      )
    )
      continue;
    await expectStatus(
      await apiJSON(`${endpoint}/grants`, {
        ...(grant.role_id === null
          ? { username: grant.username }
          : { role_id: grant.role_id }),
        access_role_id: grant.access_role_id,
      }),
      204,
    );
  }
  for (const grantID of removedIDs) {
    signal?.throwIfAborted();
    const removed = current.find((item) => item.id === grantID);
    if (removed && !grants.some((item) => sameSubject(item, removed)))
      await apiDelete(`${endpoint}/grants/${grantID}`);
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
  return readJSON<ServerAccess>(
    await expectStatus(
      await apiJSON(
        `/api/v1/servers/${encodeURIComponent(serverID)}/owner`,
        { user_id: userID },
        { method: "PUT" },
      ),
      200,
    ),
  );
}
