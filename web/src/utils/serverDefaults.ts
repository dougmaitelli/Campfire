import type { Ember } from "../api/embers";
import type { Server, ServerPort } from "../api/servers";
import type { Spark, PortAllocation } from "../api/sparks";
import { NetworkProtocol } from "../contracts/domains";

import { ResourceLimits } from "../config/policies";

// Keep typed (including incomplete) text local to the wizard.
export type PortRow = ServerPort & {
  targetText?: string;
  allocateOnCreate?: boolean;
};
export function parsePortTarget(text: string) {
  const match = /^(\d{1,5})(?:\/(tcp|udp))?$/i.exec(text.trim());
  if (!match) return;
  const container = Number(match[1]);
  if (container < 1 || container > ResourceLimits.MaxPort) return;
  const suffix = match[2]?.toLowerCase();
  const protocol =
    suffix === "udp"
      ? NetworkProtocol.UDP
      : suffix === "tcp"
        ? NetworkProtocol.TCP
        : undefined;
  return { container, protocol };
}
export function portTargetText(row: PortRow) {
  return (
    row.targetText ??
    (row.container_port ? `${row.container_port}/${row.protocol}` : "")
  );
}
export function changePortTarget(row: PortRow, text: string): Partial<PortRow> {
  const target = parsePortTarget(text);
  return {
    targetText: text,
    container_port: target?.container ?? 0,
    protocol: target?.protocol ?? row.protocol,
    ...(row.allocateOnCreate &&
      (target?.container !== row.container_port ||
        (target.protocol && target.protocol !== row.protocol)) && {
        allocateOnCreate: false,
        host_port: 0,
        bind_ip: "",
      }),
    ...(target?.protocol &&
      row.protocol !== target.protocol && { host_port: 0, bind_ip: "" }),
  };
}
export function blankPort(): PortRow {
  return {
    container_port: 0,
    host_port: 0,
    bind_ip: "",
    protocol: NetworkProtocol.TCP,
  };
}
export function portMappingError(rows: PortRow[], saved: ServerPort[] = []) {
  if (rows.length > ResourceLimits.MaxPorts)
    return {
      field: "count",
      key: "serverDrawer.tooManyMappings",
      index: -1,
    } as const;
  // Grandfather duplicate targets only when the entire ordered mapping list is unchanged.
  const unchanged =
    rows.length === saved.length &&
    rows.every((p, i) => {
      const prior = saved[i];
      return (
        prior &&
        p.bind_ip === prior.bind_ip &&
        p.host_port === prior.host_port &&
        p.container_port === prior.container_port &&
        p.protocol === prior.protocol
      );
    });
  const seen: ServerPort[] = [];
  for (const [index, row] of rows.entries()) {
    if (!parsePortTarget(portTargetText(row)))
      return {
        index,
        field: "target",
        key: "serverDrawer.invalidPortTarget",
      } as const;
    if (!row.host_port || !row.bind_ip)
      return {
        index,
        field: "host",
        key: "serverDrawer.missingHostPort",
      } as const;
    if (
      !unchanged &&
      seen.some(
        (p) =>
          p.container_port === row.container_port &&
          p.protocol === row.protocol,
      )
    )
      return {
        index,
        field: "target",
        key: "serverDrawer.duplicateContainerPort",
      } as const;
    if (!hostAvailable(row, row.host_port, seen))
      return {
        index,
        field: "host",
        key: "serverDrawer.duplicateHostPort",
      } as const;
    seen.push(row);
  }
  return null;
}

// Strip UI-only text, never mapping rows. Validation decides whether to submit.
export function serverPorts(rows: PortRow[]): ServerPort[] {
  return rows.map(({ container_port, host_port, protocol, bind_ip }) => ({
    container_port,
    host_port,
    protocol,
    bind_ip,
  }));
}
export function occupiedPorts(
  spark: Spark | undefined,
  servers: Server[],
  excludedID?: string,
) {
  return servers
    .filter(
      (server) => server.spark_id === spark?.id && server.id !== excludedID,
    )
    .flatMap((server) => server.ports);
}
export function hostAvailable(
  a: Pick<PortAllocation, "protocol" | "bind_ip">,
  host: number,
  used: ServerPort[],
) {
  return !used.some(
    (p) =>
      p.host_port === host &&
      p.protocol === a.protocol &&
      (p.bind_ip === a.bind_ip ||
        (p.bind_ip.includes(":") === a.bind_ip.includes(":") &&
          [p.bind_ip, a.bind_ip].some(
            (ip) => ip === "0.0.0.0" || ip === "::",
          ))),
  );
}
// Never offer an occupied configured port as a new allocation. Provisioning's
// normal port list is filtered to free ranges, so use the manager's full list.
export function newAllocationBinds(
  spark: Spark,
  target: { container: number; protocol: ServerPort["protocol"] },
  used: PortRow[],
) {
  const ranges = spark.configured_port_allocations ?? spark.port_allocations;
  if (
    ranges.length + used.filter((p) => p.allocateOnCreate).length >=
      ResourceLimits.MaxSparkPortRanges ||
    ranges.some(
      (r) =>
        r.protocol === target.protocol &&
        r.start <= target.container &&
        r.end >= target.container,
    )
  )
    return [];
  const binds = ranges.length
    ? [...new Set(ranges.map((r) => r.bind_ip))]
    : ["0.0.0.0"];
  return binds.filter((bindIP) =>
    hostAvailable(
      { bind_ip: bindIP, protocol: target.protocol },
      target.container,
      used,
    ),
  );
}

export function defaultPorts(
  spark: Spark | undefined,
  ember: Ember | undefined,
  servers: Server[],
): PortRow[] {
  const used = occupiedPorts(spark, servers);
  return (ember?.required_ports ?? []).map(({ container, protocol }) => {
    const a = spark?.port_allocations.find(
      (a) =>
        a.protocol === protocol &&
        container >= a.start &&
        container <= a.end &&
        hostAvailable(a, container, used),
    );
    const row = {
      container_port: container,
      protocol,
      bind_ip: a?.bind_ip ?? "",
      host_port: a ? container : 0,
    };
    if (a) used.push(row);
    return row;
  });
}

function inheritedName(ember: Ember | undefined) {
  return ember?.name.slice(0, ResourceLimits.NameLength) ?? "";
}

// Only ordinary creation inherits these fields. Copies and imports carry
// their own configuration, and revision review starts with saved values.
export function emberDefaults(
  ember: Ember | undefined,
  spark: Spark | undefined,
  servers: Server[],
  previous?: { name: string; ember: Ember | undefined },
) {
  const commands = Object.keys(ember?.startup_commands ?? {});
  const name =
    previous?.name.trim() && previous.name !== inheritedName(previous.ember)
      ? previous.name
      : inheritedName(ember);
  return {
    name,
    ember_id: ember?.id ?? "",
    image: Object.values(ember?.images ?? {})[0] ?? "",
    startup_command: commands.length === 1 ? (commands[0] ?? "") : "",
    startup_override: undefined,
    variables: Object.fromEntries(
      (ember?.variables ?? [])
        .filter((variable) => !variable.hidden)
        .map((variable) => [variable.name, variable.default]),
    ),
    ports: defaultPorts(spark, ember, servers),
  };
}
// Copies keep the source targets and allocate new bindings on the destination.
export function copyPorts(
  spark: Spark | undefined,
  ports: ServerPort[],
  servers: Server[],
): PortRow[] {
  const used = occupiedPorts(spark, servers);
  return ports.map((port) => {
    for (const a of spark?.port_allocations ?? []) {
      if (a.protocol !== port.protocol) continue;
      for (let host = a.start; host <= a.end; host++) {
        if (!hostAvailable(a, host, used)) continue;
        const row = { ...port, bind_ip: a.bind_ip, host_port: host };
        used.push(row);
        return row;
      }
    }
    return { ...port, host_port: 0, bind_ip: "" };
  });
}
