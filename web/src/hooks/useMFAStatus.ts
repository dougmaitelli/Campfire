import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { readMFA, type MFAStatus } from "../api/mfa";

export interface MFAState {
  status: MFAStatus | null;
  loading: boolean;
  error: string | null;
  refresh: () => void;
}

export function useMFAStatus(enabled: boolean): MFAState | null {
  const { t } = useTranslation();
  const [status, setStatus] = useState<MFAStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [revision, setRevision] = useState(0);
  function refresh() {
    setStatus(null);
    setError(null);
    setLoading(true);
    setRevision((value) => value + 1);
  }
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    void readMFA(controller.signal)
      .then((value) => {
        if (!controller.signal.aborted) {
          setStatus(value);
          setError(null);
          setLoading(false);
        }
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted) {
          setStatus(null);
          setError(cause instanceof Error ? cause.message : t("mfa.failed"));
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [enabled, revision, t]);
  return enabled ? { status, loading, error, refresh } : null;
}
