import type { AuthState } from "./contracts/auth";
import { Permission } from "./contracts/permissions";
import { ScheduleAction, ServerAction } from "./contracts/domains";
import { isEnumValue } from "./utils/validation";

interface Principal extends Partial<
  Pick<AuthState, "authenticated" | "admin" | "view_as">
> {
  permissions?: readonly Permission[];
}

interface ServerSubject {
  permissions: readonly Permission[];
  can_manage_access?: boolean;
}

const platformRequirements = {
  createServers: [Permission.ServersCreate],
  manageAllServers: [Permission.ServersManageAll],
  manageSparks: [Permission.SparksManage],
  manageEmbers: [Permission.EmbersManage],
  manageUsers: [Permission.UsersManage],
  manageRoles: [Permission.RolesManage],
  transferServers: [Permission.SparksManage, Permission.ServersManageAll],
} as const;

export type AdminResourceOperation =
  "manageSparks" | "manageEmbers" | "manageUsers" | "manageRoles";

const serverRequirements = {
  view: [Permission.ServerView],
  operate: [Permission.ServerOperate],
  syncConfiguration: [Permission.ServerOperate],
  configure: [Permission.ServerConfigure],
  delete: [Permission.ServerDelete],
  reinstall: [Permission.ServerReinstall],
  readConsole: [Permission.ServerConsoleRead],
  writeConsole: [Permission.ServerConsoleWrite],
  readFiles: [Permission.ServerFilesRead],
  writeFiles: [Permission.ServerFilesWrite],
  deleteFiles: [Permission.ServerFilesDelete],
  readBackups: [Permission.ServerBackupsRead],
  createBackups: [Permission.ServerBackupsCreate],
  restoreBackups: [Permission.ServerBackupsRestore],
  downloadBackups: [Permission.ServerBackupsDownload],
  deleteBackups: [Permission.ServerBackupsDelete],
  readSchedules: [Permission.ServerSchedulesRead],
  manageSchedules: [Permission.ServerSchedulesManage],
  runSchedules: [Permission.ServerSchedulesRun],
  copy: [Permission.ServerConfigure],
  copyFiles: [Permission.ServerConfigure, Permission.ServerFilesRead],
} as const;

type ServerOperation =
  | keyof typeof serverRequirements
  | "manageAccess"
  | "runPlugins"
  | "edit"
  | "transfer"
  | "updateEmber";

export function canPerformPlatform(
  principal: Principal | null | undefined,
  operation:
    | keyof typeof platformRequirements
    | "administration"
    | "assignServerOwner"
    | "manageIntegrations"
    | "managePlugins"
    | "previewUsers",
): boolean {
  switch (operation) {
    case "administration":
    case "assignServerOwner":
      return principal?.admin === true;
    case "previewUsers":
    case "manageIntegrations":
    case "managePlugins":
      return principal?.admin === true && !principal.view_as;
  }
  return (
    principal?.admin === true ||
    platformRequirements[operation].every(
      (permission) => principal?.permissions?.includes(permission) === true,
    )
  );
}

export function canAccessAdminResource(
  principal: Principal | null | undefined,
  operation: AdminResourceOperation,
): boolean {
  return (
    canPerformPlatform(principal, "administration") &&
    platformRequirements[operation].every(
      (permission) => principal?.permissions?.includes(permission) === true,
    )
  );
}

// Server grants are already expanded and restricted by the API. A platform
// administrator flag must never override the grants returned for a server.
export function canPerformServer(
  server: ServerSubject | null | undefined,
  operation: ServerOperation,
  principal?: Principal | null,
): boolean {
  if (!server?.permissions.includes(Permission.ServerView)) return false;
  switch (operation) {
    case "manageAccess":
      return server.can_manage_access === true;
    case "runPlugins":
      return (
        principal?.authenticated === true &&
        !principal.view_as &&
        server.permissions.includes(Permission.ServerPluginsRun)
      );
    case "edit":
      return (
        canPerformServer(server, "configure") ||
        canPerformServer(server, "manageAccess")
      );
    case "transfer":
      return canPerformPlatform(principal, "transferServers");
    case "updateEmber":
      return canPerformPlatform(principal, "manageAllServers");
    default:
      return (
        serverRequirements[operation].every((permission) =>
          server.permissions.includes(permission),
        ) &&
        (!(operation === "copy" || operation === "copyFiles") ||
          canPerformPlatform(principal, "createServers"))
      );
  }
}

function serverActionPermission(action: ServerAction): Permission | undefined {
  switch (action) {
    case ServerAction.Install:
    case ServerAction.Start:
    case ServerAction.Stop:
    case ServerAction.Restart:
    case ServerAction.Kill:
      return Permission.ServerOperate;
    case ServerAction.Update:
    case ServerAction.UpdateRuntime:
    case ServerAction.Reinstall:
      return Permission.ServerReinstall;
    case ServerAction.Backup:
      return Permission.ServerBackupsCreate;
    case ServerAction.Restore:
      return Permission.ServerBackupsRestore;
    case ServerAction.Command:
      return Permission.ServerConsoleWrite;
    default:
      return undefined;
  }
}

export function canPerformServerAction(
  server: ServerSubject | null | undefined,
  action: ServerAction,
): boolean {
  const permission = serverActionPermission(action);
  return (
    canPerformServer(server, "view") &&
    permission !== undefined &&
    server?.permissions.includes(permission) === true
  );
}

export function canManageSchedule(
  server: ServerSubject | null | undefined,
  action: ServerAction,
  principal?: Principal | null,
): boolean {
  return (
    canPerformServer(server, "manageSchedules") &&
    isEnumValue(ScheduleAction, action) &&
    (action === ScheduleAction.Plugin
      ? canPerformPlatform(principal, "managePlugins")
      : canPerformServerAction(server, action))
  );
}

export function canRunSchedule(
  server: ServerSubject | null | undefined,
  action: ServerAction,
  principal?: Principal | null,
  pluginManual = false,
): boolean {
  return (
    canPerformServer(server, "runSchedules") &&
    isEnumValue(ScheduleAction, action) &&
    (action === ScheduleAction.Plugin
      ? pluginManual && canPerformPlatform(principal, "managePlugins")
      : canPerformServerAction(server, action))
  );
}

export function canRetryExecution(
  server: ServerSubject | null | undefined,
  action: ServerAction,
  scheduled: boolean,
): boolean {
  return scheduled
    ? canRunSchedule(server, action)
    : canPerformServerAction(server, action);
}
