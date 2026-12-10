import { RuntimeState } from "../contracts/domains";
import type { RuntimeStatus } from "../api/runtime";
import type { Server, ServerPort } from "../api/servers";

export function sameBindings(a: ServerPort[], b: ServerPort[]) {
  const key = (ports: ServerPort[]) =>
    JSON.stringify(
      ports
        .map((p) => [p.bind_ip, p.host_port, p.container_port, p.protocol])
        .map((p) => JSON.stringify(p))
        .sort(),
    );
  return key(a) === key(b);
}

// Stop live reads once there is no outstanding change or operation to observe.
export function needsResourceRefresh(
  saved: Server & { runtime: RuntimeStatus | undefined },
) {
  const status = saved.runtime;
  if (!status || status.state === RuntimeState.Unknown || status.busy)
    return true;
  if (status.state !== RuntimeState.Running) return false;
  const r = status.running_resources;
  return (
    !!status.restart_required ||
    !!saved.deployment_sync_required ||
    (!!r &&
      (r.cpu_limit !== saved.cpu_limit ||
        r.memory_mb !== saved.memory_mb ||
        (r.disk_mb !== undefined && r.disk_mb !== saved.disk_mb) ||
        !sameBindings(r.ports, saved.ports)))
  );
}
