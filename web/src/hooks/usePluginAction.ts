import { useCallback, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { APIError } from "../api/client";

export function usePluginAction(onConflict?: () => void | Promise<void>) {
  const { t } = useTranslation();
  const pending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const clearError = useCallback(() => setError(null), []);

  async function perform(action: () => Promise<void>) {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    clearError();
    try {
      await action();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : t("plugins.failed"));
      if (
        cause instanceof APIError &&
        cause.code !== "plugin.queue_full" &&
        (cause.status === 404 || cause.status === 409 || cause.status === 412)
      )
        await onConflict?.();
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }

  return { busy, error, perform, clearError };
}
