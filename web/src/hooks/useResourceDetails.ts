import { useCallback, useEffect, useEffectEvent, useState } from "react";
import { APIError, API_READ_TIMEOUT_MS } from "../api/client";
import i18n from "../i18n";

// Single-resource reads. Polling and closing on a missing resource are opt-in.
export function useResourceDetails<T>(
  load: ((signal: AbortSignal) => Promise<T>) | null,
  {
    onMissing,
    pollIntervalMs,
    pollWhile,
  }: {
    onMissing?: (cause: APIError) => void | boolean;
    pollIntervalMs?: number;
    pollWhile?: (data: T) => boolean;
  } = {},
) {
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(
    () => setRevision((previous) => previous + 1),
    [],
  );
  const [snapshot, setSnapshot] = useState<{
    load: typeof load;
    revision: number;
    data?: T;
    error?: string;
  }>();
  const shouldPoll = useEffectEvent((data: T) => pollWhile?.(data) ?? true);
  const missing = useEffectEvent(
    (cause: APIError) => onMissing !== undefined && onMissing(cause) !== false,
  );
  useEffect(() => {
    if (!load) return;
    const request = load;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const data = await request(
          AbortSignal.any([
            controller.signal,
            AbortSignal.timeout(API_READ_TIMEOUT_MS),
          ]),
        );
        if (!controller.signal.aborted) setSnapshot({ load, revision, data });
        if (pollIntervalMs && !shouldPoll(data)) return;
      } catch (cause) {
        if (controller.signal.aborted) return;
        if (cause instanceof APIError && cause.status === 404 && missing(cause))
          return;
        const error =
          cause instanceof Error
            ? cause.message
            : i18n.t("resourceDetailsDrawer.unableToLoadDetails");
        if (
          cause instanceof APIError &&
          (cause.status === 401 || cause.status === 403)
        ) {
          setSnapshot({ load, revision, error });
          return;
        }
        setSnapshot((previous) => ({
          ...(previous?.load === load && previous.revision === revision
            ? previous
            : {}),
          load,
          revision,
          error,
        }));
      }
      if (pollIntervalMs && !controller.signal.aborted)
        timer = setTimeout(() => void read(), pollIntervalMs);
    }
    void read();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [load, pollIntervalMs, revision]);
  const current =
    snapshot?.load === load && snapshot.revision === revision
      ? snapshot
      : undefined;
  return { data: current?.data, error: current?.error, refresh };
}
