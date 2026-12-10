import { apiFetch, readJSONArray } from "./client";

import { Permission } from "../contracts/permissions";
export { Permission };
export type PermissionID = Permission;

export interface PermissionDefinition {
  id: PermissionID;
  group: string;
  label: string;
  requires: PermissionID[];
}

export async function permissionCatalog(
  signal: AbortSignal,
): Promise<PermissionDefinition[]> {
  return readJSONArray<PermissionDefinition>(
    await apiFetch("/api/v1/permissions", { signal }),
  );
}

export function expandPermissions(
  selected: PermissionID[],
  catalog: PermissionDefinition[],
): PermissionID[] {
  const result = new Set(selected);
  for (;;) {
    const before = result.size;
    for (const item of catalog) {
      if (result.has(item.id))
        for (const dependency of item.requires) result.add(dependency);
    }
    if (result.size === before) return [...result].sort();
  }
}

export function togglePermission(
  selected: PermissionID[],
  id: PermissionID,
  checked: boolean,
  catalog: PermissionDefinition[],
): PermissionID[] {
  if (checked) return expandPermissions([...selected, id], catalog);
  let result = selected.filter((item) => item !== id);
  for (;;) {
    const before = result.length;
    result = result.filter((item) => {
      const definition = catalog.find((entry) => entry.id === item);
      return (
        !definition ||
        definition.requires.every((dependency) => result.includes(dependency))
      );
    });
    if (result.length === before) return result;
  }
}
