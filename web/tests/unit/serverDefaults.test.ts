import { expect, test } from "vitest";
import type { Spark } from "../../src/api/sparks";
import { NetworkProtocol, RuntimeState } from "../../src/contracts/domains";
import { emptyEmber } from "../../src/components/embers/emberDraft";
import {
  blankPort,
  changePortTarget,
  parsePortTarget,
  copyPorts,
  defaultPorts,
  newAllocationBinds,
  serverPorts,
  portMappingError,
} from "../../src/utils/serverDefaults";
import { serverFixture } from "../fixtures";

const protocol = NetworkProtocol.UDP;
const spark: Spark = {
  id: "node",
  name: "Node",
  description: "",
  disabled: false,
  connected: true,
  game_address: "",
  cpu_limit: 4,
  memory_mb: 4096,
  disk_mb: 8192,
  created_at: "",
  port_allocations: [{ bind_ip: "0.0.0.0", start: 2456, end: 2458, protocol }],
};
const ember = {
  ...emptyEmber(),
  required_ports: [
    { container: 2456, protocol, primary: true },
    { container: 2457, protocol },
    { container: 2458, protocol: NetworkProtocol.TCP },
    { container: 30000, protocol },
  ],
};
const exact = {
  bind_ip: "0.0.0.0",
  host_port: 2456,
  container_port: 2456,
  protocol,
};
test("creation shows every declaration but publishes only free exact matches", () => {
  const used = serverFixture({
    id: "other",
    spark_id: spark.id,
    ports: [{ ...exact, bind_ip: "127.0.0.1", host_port: 2457 }],
    permissions: [],
    status: RuntimeState.Stopped,
  });
  const rows = defaultPorts(spark, ember, [used]);
  expect(rows.map((p) => [p.container_port, p.host_port])).toEqual([
    [2456, 2456],
    [2457, 0],
    [2458, 0],
    [30000, 0],
  ]);
  expect(portMappingError(rows)).toMatchObject({
    index: 1,
    key: "serverDrawer.missingHostPort",
  });
  expect(serverPorts(rows)).toHaveLength(4);
  expect(portMappingError([exact, blankPort()])).toMatchObject({
    index: 1,
    key: "serverDrawer.invalidPortTarget",
  });
  expect(portMappingError([])).toBeNull();
  expect(defaultPorts(undefined, ember, [])).toHaveLength(4);
  expect(defaultPorts(spark, { ...ember, required_ports: null }, [])).toEqual(
    [],
  );
});
test("only missing protocol/port pairs can be added, on the Spark's configured interfaces", () => {
  const limited = {
    ...spark,
    port_allocations: [],
    configured_port_allocations: [
      { bind_ip: "127.0.0.1", start: 2456, end: 2458, protocol },
    ],
  };
  expect(
    newAllocationBinds(limited, { container: 2456, protocol }, []),
  ).toEqual([]);
  expect(
    newAllocationBinds(
      limited,
      { container: 2456, protocol: NetworkProtocol.TCP },
      [],
    ),
  ).toEqual(["127.0.0.1"]);
  expect(
    newAllocationBinds(limited, { container: 123, protocol }, [
      { ...exact, host_port: 123 },
    ]),
  ).toEqual([]);
  expect(
    changePortTarget({ ...exact, allocateOnCreate: true }, "123/udp"),
  ).toMatchObject({ host_port: 0, allocateOnCreate: false });
});

test("the editable target accepts declared and custom ports without leaking draft text", () => {
  for (const invalid of ["0", "65536", "1.5", "22/http", "-1"])
    expect(parsePortTarget(invalid)).toBeUndefined();
  const row = { ...exact, ...changePortTarget(exact, "65535") };
  expect(serverPorts([row])).toEqual([{ ...exact, container_port: 65535 }]);
  expect(changePortTarget(row, "123/TCP")).toMatchObject({
    container_port: 123,
    protocol: NetworkProtocol.TCP,
    host_port: 0,
    bind_ip: "",
  });
});

test("duplicate targets and conflicting host bindings block save; TCP and UDP are distinct", () => {
  expect(
    portMappingError([exact, { ...exact, host_port: 30000 }]),
  ).toMatchObject({ index: 1, key: "serverDrawer.duplicateContainerPort" });
  expect(
    portMappingError([
      exact,
      { ...exact, container_port: 30000, bind_ip: "127.0.0.1" },
    ]),
  ).toMatchObject({ index: 1, key: "serverDrawer.duplicateHostPort" });
  expect(
    portMappingError([exact, { ...exact, protocol: NetworkProtocol.TCP }]),
  ).toBeNull();
});

test("only unchanged legacy target aliases survive a metadata edit", () => {
  const saved = [exact, { ...exact, host_port: 30000 }];
  expect(
    portMappingError(
      saved.map((p) => ({ ...p })),
      saved,
    ),
  ).toBeNull();
  expect(
    portMappingError([exact, { ...exact, host_port: 30001 }], saved)?.field,
  ).toBe("target");
});

test("all declarations remain visible when the published mapping limit is exceeded", () => {
  const requiredPorts = Array.from({ length: 33 }, (_, i) => ({
    container: 2456 + i,
    protocol,
  }));
  const rows = defaultPorts(
    {
      ...spark,
      port_allocations: [{ ...spark.port_allocations[0]!, end: 2488 }],
    },
    { ...ember, required_ports: requiredPorts },
    [],
  );
  expect(rows).toHaveLength(33);
  expect(portMappingError(rows)?.field).toBe("count");
  expect(portMappingError(rows.slice(1))).toBeNull();
});

test("copy retains the source targets and can use a different free host port", () => {
  const used = serverFixture({
    id: "source",
    spark_id: spark.id,
    ports: [exact],
    permissions: [],
    status: RuntimeState.Stopped,
  });
  expect(copyPorts(spark, [exact], [used])).toEqual([
    { ...exact, host_port: 2457 },
  ]);
  expect(copyPorts(spark, [], [used])).toEqual([]);
});
