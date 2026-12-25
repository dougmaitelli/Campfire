import { useMemo } from "react";
import type { MonitoringSnapshot } from "../../api/monitoring";
import type { Server } from "../../api/servers";
import { useServerRuntime } from "../../hooks/useServerRuntime";
import { useResourceLinks } from "../../routing/useResourceLinks";

export function useServerTable(
  inventory: Server[],
  {
    snapshot,
    elapsed,
  }: { snapshot: MonitoringSnapshot | null; elapsed: number },
) {
  const links = useResourceLinks();
  const { inventoryByID, ids } = useMemo(() => {
    const inventoryByID = new Map(
      inventory.map((server) => [server.id, server]),
    );
    return { inventoryByID, ids: [...inventoryByID.keys()] };
  }, [inventory]);
  const runtime = useServerRuntime(ids);
  const monitoredByID = useMemo(
    () => new Map(snapshot?.servers.map((server) => [server.id, server])),
    [snapshot],
  );
  const disabledSparks = useMemo(
    () =>
      new Set(
        snapshot?.sparks
          ?.filter((spark) => spark.disabled)
          .map((spark) => spark.id),
      ),
    [snapshot],
  );
  return {
    links,
    inventoryByID,
    monitoredByID,
    disabledSparks,
    runtime,
    now: (snapshot?.collected_at ?? 0) + elapsed,
    elapsed,
  };
}
