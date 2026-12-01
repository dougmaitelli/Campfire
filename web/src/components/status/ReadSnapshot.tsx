import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../forms/Button";
import { InlineMessage } from "./InlineMessage";
import { API_READ_TIMEOUT_MS } from "../../api/client";

// Mount on demand. Neither opening a profile nor browsing the Spark list polls a node.
export function ReadSnapshot<T>({
  load,
  children,
}: {
  load: (signal: AbortSignal) => Promise<T>;
  children: (value: T) => ReactNode;
}) {
  const { t } = useTranslation();
  const [request, setRequest] = useState(0);
  const [state, setState] = useState<{ data: T } | { error: string }>();
  useEffect(() => {
    const c = new AbortController();
    void load(
      AbortSignal.any([c.signal, AbortSignal.timeout(API_READ_TIMEOUT_MS)]),
    )
      .then((data) => {
        if (!c.signal.aborted) setState({ data });
      })
      .catch((cause: unknown) => {
        if (!c.signal.aborted)
          setState({
            error: cause instanceof Error ? cause.message : t("fleet.failed"),
          });
      });
    return () => c.abort();
  }, [load, request, t]);
  const refresh = (
    <Button
      type="button"
      disabled={!state}
      onClick={() => {
        setState(undefined);
        setRequest((n) => n + 1);
      }}
    >
      {t("common.refresh")}
    </Button>
  );
  return (
    <>
      {!state ? (
        <p role="status">{t("common.loading")}</p>
      ) : "error" in state ? (
        <InlineMessage role="alert">{state.error}</InlineMessage>
      ) : (
        children(state.data)
      )}
      {refresh}
    </>
  );
}
