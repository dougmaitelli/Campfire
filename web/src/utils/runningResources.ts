import { RuntimeState } from "../contracts/domains";
import type { RuntimeStatus } from "../api/runtime";
import type { Server, ServerPort } from "../api/servers";

function sameBindings(a: ServerPort[], b: ServerPort[]) {
  const key = (ports: ServerPort[]) =>
    JSON.stringify(
      ports
        .map((p) => [p.bind_ip, p.host_port, p.container_port, p.protocol])
        .map((p) => JSON.stringify(p))
        .sort(),
    );
  return key(a) === key(b);
}

export type ResourceReading<T> =
  { state: "unknown" | "confirmed" } | { state: "different"; current: T };

export interface ResourceComparison {
  cpu: ResourceReading<number>;
  memory: ResourceReading<number>;
  disk: ResourceReading<number>;
  ports: ResourceReading<ServerPort[]>;
}

function compare<T>(
  current: T | undefined,
  saved: T,
  equal = (a: T, b: T) => a === b,
): ResourceReading<T> {
  if (current === undefined) return { state: "unknown" };
  return equal(current, saved)
    ? { state: "confirmed" }
    : { state: "different", current };
}

export function compareRunningResources(
  saved: Pick<Server, "cpu_limit" | "memory_mb" | "disk_mb" | "ports">,
  running: NonNullable<RuntimeStatus["running_resources"]>,
): ResourceComparison {
  return {
    cpu: compare(running.cpu_limit, saved.cpu_limit),
    memory: compare(running.memory_mb, saved.memory_mb),
    disk: compare(running.disk_mb, saved.disk_mb),
    ports: compare(running.ports, saved.ports, sameBindings),
  };
}

export function observeResources(
  saved: Server,
  status: RuntimeStatus | undefined,
) {
  if (!status || status.busy || status.state === RuntimeState.Unknown)
    return { unavailable: true, refresh: true };
  if (status.state !== RuntimeState.Running)
    return { unavailable: false, refresh: false };
  if (!status.running_resources) return { unavailable: true, refresh: true };

  const comparison = compareRunningResources(saved, status.running_resources);
  return {
    unavailable: false,
    comparison,
    refresh:
      !!status.restart_required ||
      !!saved.deployment_sync_required ||
      Object.values(comparison).some(
        (reading) => reading.state !== "confirmed",
      ),
  };
}
