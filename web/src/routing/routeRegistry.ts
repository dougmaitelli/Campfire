import type { AuthState } from "../contracts/auth";
import {
  canPerformPlatform,
  type AdminResourceOperation,
} from "../permissions";
import { ResourceKind, ServerTab } from "../contracts/domains";
import { lazy, type ComponentType } from "react";

export type InspectionProps = { id: string; onClose: () => void };

interface ResourceDefinition {
  kind: ResourceKind;
  operation?: AdminResourceOperation;
  numericID?: boolean;
  defaultTab?: ServerTab;
  Drawer: ComponentType<InspectionProps>;
}

export interface RouteDefinition {
  Page: ComponentType;
  access: "all" | "administration" | "managePlugins";
  placement: "sidebar" | "toolbar";
  resource?: ResourceDefinition;
}

// Keep page rendering, access, and resource inspection together. Lazy imports
// let navigation and link helpers use the registry without loading every page.
export const routeRegistry = {
  dashboard: {
    Page: lazy(() =>
      import("../pages/DashboardPage").then((m) => ({
        default: m.DashboardPage,
      })),
    ),
    access: "all",
    placement: "sidebar",
  },
  sparks: {
    Page: lazy(() =>
      import("../pages/SparksPage").then((m) => ({ default: m.SparksPage })),
    ),
    access: "administration",
    placement: "sidebar",
    resource: {
      kind: ResourceKind.Spark,
      operation: "manageSparks",
      Drawer: lazy(() =>
        import("./resourceDrawers").then((m) => ({ default: m.InspectSpark })),
      ),
    },
  },
  embers: {
    Page: lazy(() =>
      import("../pages/EmbersPage").then((m) => ({ default: m.EmbersPage })),
    ),
    access: "administration",
    placement: "sidebar",
    resource: {
      kind: ResourceKind.Ember,
      operation: "manageEmbers",
      Drawer: lazy(() =>
        import("./resourceDrawers").then((m) => ({ default: m.InspectEmber })),
      ),
    },
  },
  servers: {
    Page: lazy(() =>
      import("./ServerRoute").then((m) => ({ default: m.ServerRoute })),
    ),
    access: "all",
    placement: "sidebar",
    resource: {
      kind: ResourceKind.Server,
      defaultTab: ServerTab.Console,
      Drawer: lazy(() =>
        import("./resourceDrawers").then((m) => ({ default: m.InspectServer })),
      ),
    },
  },
  backups: {
    Page: lazy(() =>
      import("../pages/BackupsPage").then((m) => ({ default: m.BackupsPage })),
    ),
    access: "all",
    placement: "sidebar",
  },
  jobs: {
    Page: lazy(() =>
      import("../pages/JobsPage").then((m) => ({ default: m.JobsPage })),
    ),
    access: "administration",
    placement: "sidebar",
  },
  users: {
    Page: lazy(() =>
      import("../pages/UsersPage").then((m) => ({ default: m.UsersPage })),
    ),
    access: "administration",
    placement: "sidebar",
    resource: {
      kind: ResourceKind.User,
      operation: "manageUsers",
      numericID: true,
      Drawer: lazy(() =>
        import("./resourceDrawers").then((m) => ({ default: m.InspectUser })),
      ),
    },
  },
  roles: {
    Page: lazy(() =>
      import("../pages/RolesPage").then((m) => ({ default: m.RolesPage })),
    ),
    access: "administration",
    placement: "sidebar",
    resource: {
      kind: ResourceKind.Role,
      operation: "manageRoles",
      numericID: true,
      Drawer: lazy(() =>
        import("./resourceDrawers").then((m) => ({ default: m.InspectRole })),
      ),
    },
  },
  schedules: {
    Page: lazy(() =>
      import("../pages/SchedulesPage").then((m) => ({
        default: m.SchedulesPage,
      })),
    ),
    access: "all",
    placement: "sidebar",
    resource: {
      kind: ResourceKind.Schedule,
      Drawer: lazy(() =>
        import("./resourceDrawers").then((m) => ({
          default: m.InspectSchedule,
        })),
      ),
    },
  },
  notifications: {
    Page: lazy(() =>
      import("../pages/NotificationsPage").then((m) => ({
        default: m.NotificationsPage,
      })),
    ),
    access: "all",
    placement: "toolbar",
  },
  statusPages: {
    Page: lazy(() =>
      import("../pages/StatusPagesPage").then((m) => ({
        default: m.StatusPagesPage,
      })),
    ),
    access: "administration",
    placement: "sidebar",
  },
  plugins: {
    Page: lazy(() =>
      import("../pages/PluginsPage").then((m) => ({ default: m.PluginsPage })),
    ),
    access: "managePlugins",
    placement: "sidebar",
  },
  audit: {
    Page: lazy(() =>
      import("../pages/AuditPage").then((m) => ({ default: m.AuditPage })),
    ),
    access: "administration",
    placement: "sidebar",
  },
} satisfies Record<string, RouteDefinition>;

export type PageID = keyof typeof routeRegistry;

export function canAccessPage(
  session: AuthState | null,
  page: PageID,
): boolean {
  const { access } = routeRegistry[page];
  return access === "all" || canPerformPlatform(session, access);
}

export function getRoute(id: string): RouteDefinition | undefined {
  return Object.hasOwn(routeRegistry, id)
    ? routeRegistry[id as PageID]
    : undefined;
}

export function getResourceRoute(kind: ResourceKind) {
  return Object.entries(routeRegistry).find(
    ([, route]) => (route as RouteDefinition).resource?.kind === kind,
  ) as [PageID, RouteDefinition] | undefined;
}

export function parseResourceRoute(route: string) {
  const parts = route.replace(/^#/, "").split("?")[0]!.split("/");
  const [page = "", encodedID = "", section] = parts;
  // A plugin tab must match the whole destination, not just a valid prefix.
  const tab =
    section?.startsWith("plugin:") && parts.length > 3
      ? parts.slice(2).join("/")
      : section;
  try {
    return { page, id: decodeURIComponent(encodedID), tab };
  } catch {
    return { page, id: "", tab };
  }
}
