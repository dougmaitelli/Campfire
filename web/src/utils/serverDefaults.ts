import type { Ember } from "../api/embers";
import type { Server, ServerPort } from "../api/servers";
import type { Spark } from "../api/sparks";

type TargetPort = { container: number; protocol: ServerPort["protocol"] };

function portAllocator(
  spark: Spark,
  servers: Server[],
  draft: ServerPort[],
  excludedID?: string,
) {
  const used = new Map<string, Set<string>>();
  function reserve(port: ServerPort) {
    const key = `${port.protocol}/${port.host_port}`;
    const ips = used.get(key) ?? new Set<string>();
    ips.add(port.bind_ip);
    used.set(key, ips);
  }
  for (const server of servers) {
    if (server.id !== excludedID && server.spark_id === spark.id)
      server.ports.forEach(reserve);
  }
  draft.forEach(reserve);
  return (
    target?: TargetPort,
    preferMatchingHost = false,
  ): ServerPort | undefined => {
    const ranges = spark.port_allocations.filter(
      (a) => !target || a.protocol === target.protocol,
    );
    const pick = (exact?: number) => {
      for (const a of ranges) {
        if (exact !== undefined && (exact < a.start || exact > a.end)) continue;
        for (let host = exact ?? a.start; host <= (exact ?? a.end); host++) {
          const ips = used.get(`${a.protocol}/${host}`);
          const overlaps =
            ips &&
            [...ips].some(
              (ip) =>
                ip === a.bind_ip ||
                (ip.includes(":") === a.bind_ip.includes(":") &&
                  [ip, a.bind_ip].some((s) => s === "0.0.0.0" || s === "::")),
            );
          if (overlaps) continue;
          const mapping = {
            bind_ip: a.bind_ip,
            host_port: host,
            container_port: target?.container ?? host,
            protocol: a.protocol,
          };
          reserve(mapping);
          return mapping;
        }
      }
    };
    return (
      (preferMatchingHost && target ? pick(target.container) : undefined) ??
      pick()
    );
  };
}

export function nextPortMapping(
  spark: Spark | undefined,
  ember: Ember | undefined,
  servers: Server[],
  draft: ServerPort[],
  excludedID?: string,
) {
  if (!spark) return;
  const allocate = portAllocator(spark, servers, draft, excludedID);
  for (const target of ember?.required_ports ?? []) {
    if (
      draft.some(
        (p) =>
          p.container_port === target.container &&
          p.protocol === target.protocol,
      )
    )
      continue;
    const mapping = allocate(target, true);
    if (mapping) return mapping;
  }
  return allocate();
}

export function defaultPorts(
  spark: Spark | undefined,
  ember: Ember | undefined,
  servers: Server[],
  excludedID?: string,
  mappings?: ServerPort[],
): ServerPort[] {
  if (!spark || (!ember && !mappings)) return [];
  const allocate = portAllocator(spark, servers, [], excludedID);
  const required = mappings
    ? mappings.map((port) => ({
        container: port.container_port,
        protocol: port.protocol,
      }))
    : (ember?.required_ports ?? []);
  const result: ServerPort[] = [];
  for (const port of required) {
    const mapping = allocate(port);
    if (mapping) result.push(mapping);
  }
  return result;
}

export function defaultVariables(
  ember: Ember | undefined,
): Record<string, string> {
  return Object.fromEntries(
    (ember?.variables ?? [])
      .filter((variable) => !variable.hidden)
      .map((variable) => [variable.name, variable.default]),
  );
}

// Copies preserve every container mapping, including custom and empty lists.
export function copyPorts(
  spark: Spark | undefined,
  ports: ServerPort[],
  servers: Server[],
): ServerPort[] {
  if (ports.length === 0) return [];
  return defaultPorts(spark, undefined, servers, undefined, ports);
}
