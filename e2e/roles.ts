import { expect, type APIRequestContext } from "@playwright/test";
import type { Role } from "../web/src/api/access";
import { RoleScope } from "../web/src/contracts/domains";

type RoleHeaders = { "X-CSRF-Token": string; Origin: string };
type ServerAssignment = {
  serverID: string;
  username: string;
  roleID: Role["id"];
};

export async function createServerRole(
  request: APIRequestContext,
  headers: RoleHeaders,
  { name, permissions }: Pick<Role, "name" | "permissions">,
): Promise<Role> {
  const response = await request.post("/api/v1/roles", {
    headers,
    data: { name, scope: RoleScope.Server, permissions },
  });
  await expect(response).toBeOK();
  return response.json();
}

export async function addServerMember(
  request: APIRequestContext,
  headers: RoleHeaders,
  { serverID, username, roleID }: ServerAssignment,
) {
  const response = await request.post(`/api/v1/servers/${serverID}/members`, {
    headers,
    data: { username, role_id: roleID },
  });
  await expect(response).toBeOK();
}

export async function grantServerAccess(
  request: APIRequestContext,
  headers: RoleHeaders,
  { serverID, username, roleID }: ServerAssignment,
) {
  const response = await request.post(
    `/api/v1/servers/${serverID}/access/grants`,
    {
      headers,
      data: { username, access_role_id: roleID },
    },
  );
  await expect(response).toBeOK();
  const id = response.headers()["campfire-grant-id"];
  expect(id).toMatch(/^[1-9]\d*$/);
  return id;
}
