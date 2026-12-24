import type { MonitoringSnapshot, ResourceUsage } from "../../api/monitoring";
import type { RuntimeStatus } from "../../api/runtime";
import { RuntimeState } from "../../contracts/domains";

export function serverStateProps(
  policy: "runtime-only" | "dashboard",
  status: Pick<RuntimeStatus, "state" | "ready"> | undefined,
  usage: Pick<ResourceUsage, "state" | "started_at" | "stopped_at"> | undefined,
  {
    snapshot,
    elapsed,
  }: {
    snapshot: Pick<MonitoringSnapshot, "collected_at"> | null;
    elapsed: number;
  },
) {
  // A stale sample still records when the observed state began.
  const timing = {
    now: (snapshot?.collected_at ?? 0) + elapsed,
    startedAt:
      usage?.state === RuntimeState.Running ? usage.started_at : undefined,
    stoppedAt:
      usage?.state === RuntimeState.Stopped ||
      usage?.state === RuntimeState.Exited
        ? usage.stopped_at
        : undefined,
  };
  // The dashboard reports container state, not game readiness.
  if (policy === "dashboard") {
    return {
      ...timing,
      state: status?.state ?? usage?.state ?? RuntimeState.Unknown,
    };
  }
  return {
    ...timing,
    state: status?.state ?? RuntimeState.Unknown,
    ready: status?.ready ?? true,
  };
}
