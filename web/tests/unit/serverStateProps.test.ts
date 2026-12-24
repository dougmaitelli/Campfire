import { expect, test } from "vitest";
import { serverStateProps } from "../../src/components/servers/serverStateProps";
import { RuntimeState } from "../../src/contracts/domains";
import { runtimeStatus } from "../fixtures";

const clock = { snapshot: { collected_at: 100 }, elapsed: 15 };
const running = { state: RuntimeState.Running, started_at: 20, stopped_at: 10 };

test("only the dashboard falls back to usage when runtime is missing", () => {
  expect(
    serverStateProps("runtime-only", undefined, running, clock).state,
  ).toBe(RuntimeState.Unknown);
  expect(serverStateProps("dashboard", undefined, running, clock)).toEqual({
    state: RuntimeState.Running,
    now: 115,
    startedAt: 20,
    stoppedAt: undefined,
  });
});

test("list and detail use readiness while the dashboard leaves it unset", () => {
  const status = runtimeStatus({ state: RuntimeState.Running, ready: false });
  expect(
    serverStateProps("runtime-only", status, running, clock),
  ).toMatchObject({ state: RuntimeState.Running, ready: false });
  expect(
    serverStateProps("dashboard", status, running, clock),
  ).not.toHaveProperty("ready");
});

test.each(["runtime-only", "dashboard"] as const)(
  "%s handles absent observations",
  (policy) => {
    expect(
      serverStateProps(policy, undefined, undefined, {
        snapshot: null,
        elapsed: 0,
      }),
    ).toMatchObject({
      state: RuntimeState.Unknown,
      now: 0,
      startedAt: undefined,
      stoppedAt: undefined,
    });
  },
);

test.each([RuntimeState.Stopped, RuntimeState.Exited, RuntimeState.Paused])(
  "runtime wins over %s usage, but timestamps follow the usage state",
  (state) => {
    const status = runtimeStatus({ state: RuntimeState.Unknown });
    const usage = { ...running, state };
    expect(serverStateProps("dashboard", status, usage, clock)).toEqual({
      state: RuntimeState.Unknown,
      now: 115,
      startedAt: undefined,
      stoppedAt: state === RuntimeState.Paused ? undefined : 10,
    });
  },
);
