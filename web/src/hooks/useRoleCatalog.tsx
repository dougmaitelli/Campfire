import {
  createContext,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { listRoles, type Role } from "../api/access";
import {
  permissionCatalog,
  type PermissionDefinition,
} from "../api/permissions";
import { useCollection } from "./useCollection";
import { useResourceDetails } from "./useResourceDetails";

type PermissionDetails = ReturnType<
  typeof useResourceDetails<PermissionDefinition[]>
>;
const RoleCatalog = createContext<{
  roles: ReturnType<typeof useCollection<Role>>;
  revalidate: () => Promise<void>;
  permissions: PermissionDetails | null;
} | null>(null);

// Resource inspections are siblings of the page, not its descendants.
export function RoleCatalogProvider({
  children,
  withPermissions,
}: {
  children: ReactNode;
  withPermissions: boolean;
}) {
  const roles = useCollection(listRoles);
  // Inspections mounting together can all see loading=false before React commits.
  const pending = useRef<Promise<void> | null>(null);
  function revalidate() {
    pending.current ??= roles.refresh().finally(() => {
      pending.current = null;
    });
    return pending.current;
  }
  const permissions = useResourceDetails(
    withPermissions ? permissionCatalog : null,
  );
  return (
    <RoleCatalog.Provider
      value={{
        roles,
        revalidate,
        permissions: withPermissions ? permissions : null,
      }}
    >
      {children}
    </RoleCatalog.Provider>
  );
}

const skipRoles = () => Promise.resolve<Role[]>([]);
export function useRoles() {
  const shared = useContext(RoleCatalog);
  const local = useCollection(shared ? skipRoles : listRoles);
  return shared?.roles ?? local;
}

export function useInspectionRoles() {
  const shared = useContext(RoleCatalog);
  const roles = useRoles();
  // Join an in-flight list, but never seed a draft or confirm absence from a
  // list that had already settled when this inspection opened.
  const [revalidate] = useState(() =>
    roles.loading ? null : shared?.revalidate,
  );
  const [phase, setPhase] = useState<"refresh" | "waiting" | "ready">(
    revalidate ? "refresh" : "waiting",
  );
  useEffect(() => {
    if (revalidate) void revalidate().then(() => setPhase("waiting"));
  }, [revalidate]);
  // Only gate initialization: later refreshes must not unmount a live draft.
  if (phase === "waiting" && roles.canConfirmMissing) setPhase("ready");
  return {
    items: phase === "ready" ? roles.items : [],
    canConfirmMissing: phase === "ready" && roles.canConfirmMissing,
    error: phase === "refresh" || roles.loading ? null : roles.error,
    upsert: roles.upsert,
  };
}

export function useRolePermissions(page?: PermissionDetails) {
  const shared = useContext(RoleCatalog)?.permissions ?? page;
  const local = useResourceDetails(shared ? null : permissionCatalog);
  return shared ?? local;
}
