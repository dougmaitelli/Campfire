import { ServersPage } from "../pages/ServersPage";
import { ServerOperationsPage } from "../pages/ServerOperationsPage";
import { useCurrentRoute } from "./useCurrentPage";
import { ServerTab } from "../contracts/domains";
import { parseResourceRoute, routeRegistry } from "./routeRegistry";

export function ServerRoute() {
  const route = useCurrentRoute();
  const { id, tab } = parseResourceRoute(route);
  let filePath: string | undefined;
  try {
    filePath =
      tab === ServerTab.Files && route.split("/")[3]
        ? decodeURIComponent(route.split("/")[3]!)
        : undefined;
  } catch {
    filePath = undefined;
  }
  return id ? (
    <ServerOperationsPage
      key={id}
      serverID={id}
      tab={tab ?? routeRegistry.servers.resource.defaultTab}
      filePath={filePath}
    />
  ) : (
    <ServersPage />
  );
}
