import { useState } from "react";
import { useCronPreview } from "./useCronPreview";
import type { Schedule } from "../api/activity";

// Recheck at submission: a valid one-off time may pass while a form is open.
export function oneOffHasPassed(timing: ReturnType<typeof useScheduleTiming>) {
  return timing.once && timing.input.next_run_at <= Date.now() / 1000;
}

export function useScheduleTiming(schedule?: Schedule | null, active = true) {
  const [expression, setExpression] = useState(
    schedule?.cron_expression ?? "0 3 * * *",
  );
  const [timeZone, setTimeZone] = useState(
    schedule?.cron_expression
      ? schedule.time_zone
      : Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
  );
  const [once, setOnce] = useState(schedule?.cron_expression === "");
  const [runAt, setRunAt] = useState(() => {
    const date = new Date(
      (schedule?.next_run_at ?? Math.floor(Date.now() / 1000) + 3600) * 1000,
    );
    return new Date(date.getTime() - date.getTimezoneOffset() * 60000)
      .toISOString()
      .slice(0, 16);
  });
  const preview = useCronPreview(expression, timeZone, active && !once);
  const timestamp = Math.floor(new Date(runAt).getTime() / 1000);
  const valid = once ? Number.isFinite(timestamp) : preview.status === "valid";
  return {
    once,
    setOnce,
    runAt,
    setRunAt,
    expression,
    setExpression,
    timeZone,
    setTimeZone,
    preview,
    valid,
    input: {
      cron_expression: once ? "" : expression,
      next_run_at: once ? timestamp : 0,
      time_zone: timeZone,
    },
  };
}
