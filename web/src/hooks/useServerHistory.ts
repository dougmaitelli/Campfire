import { APIError, API_READ_TIMEOUT_MS } from "../api/client";
import { useEffect, useState } from "react";
import i18n from "../i18n";
import { useRequestError } from "./useRequestError";

export function useServerHistory<T>(
  serverID: string | undefined,
  load: (id: string, signal: AbortSignal) => Promise<T>,
  refreshMs: number,
) {
  const [result, setResult] = useState<{
    id: string;
    history?: T;
    error?: Error | string;
  } | null>(null);
  useEffect(() => {
    if (!serverID) return;
    const id = serverID;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      let delay = refreshMs;
      try {
        const history = await load(
          id,
          AbortSignal.any([
            controller.signal,
            AbortSignal.timeout(API_READ_TIMEOUT_MS),
          ]),
        );
        if (!controller.signal.aborted) setResult({ id, history });
      } catch (cause) {
        delay = Math.min(refreshMs, 30_000);
        const inaccessible =
          cause instanceof APIError && [401, 403, 404].includes(cause.status);
        if (!controller.signal.aborted)
          setResult((previous) => ({
            id,
            ...(!inaccessible && previous?.id === id && previous.history
              ? { history: previous.history }
              : {}),
            error:
              cause instanceof Error
                ? cause
                : i18n.t("resourceHistory.loadFailed"),
          }));
      }
      if (!controller.signal.aborted)
        timer = setTimeout(() => void poll(), delay);
    }
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [serverID, load, refreshMs]);
  const current = result?.id === serverID ? result : null;
  const { error } = useRequestError(current?.error);
  return current
    ? {
        id: current.id,
        failed: !!current.error,
        ...(current.history ? { history: current.history } : {}),
        ...(error ? { error } : {}),
      }
    : null;
}
