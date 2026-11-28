import { useEffect, useMemo, useState } from "react";
import { previewSchedule } from "../api/activity";
import { API_READ_TIMEOUT_MS } from "../api/client";
import i18n from "../i18n";

export type CronPreview =
  | { status: "pending" }
  | { status: "valid"; next: number[] }
  | { status: "error"; message: string };

export function useCronPreview(
  expression: string,
  timeZone: string,
  enabled: boolean,
): CronPreview {
  const normalized = expression.trim().replace(/\s+/g, " ");
  // Each recheck has a new identity, even when a previous request used the same cron.
  const request = useMemo(
    () => (enabled ? { normalized, timeZone } : null),
    [enabled, normalized, timeZone],
  );
  const [result, setResult] = useState<{
    request: NonNullable<typeof request>;
    preview: CronPreview;
  } | null>(null);
  useEffect(() => {
    if (!request) return;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      void previewSchedule(
        request.normalized,
        request.timeZone,
        AbortSignal.any([
          controller.signal,
          AbortSignal.timeout(API_READ_TIMEOUT_MS),
        ]),
      )
        .then((next) => {
          if (!controller.signal.aborted)
            setResult({ request, preview: { status: "valid", next } });
        })
        .catch((cause: unknown) => {
          if (!controller.signal.aborted)
            setResult({
              request,
              preview: {
                status: "error",
                message:
                  cause instanceof Error
                    ? cause.message
                    : i18n.t("cronField.unableToPreviewSchedule"),
              },
            });
        });
    }, 300);
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [request]);
  return result && result.request === request
    ? result.preview
    : { status: "pending" };
}
