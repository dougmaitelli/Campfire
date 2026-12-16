import { useId } from "react";
import { useTranslation } from "react-i18next";
import { readAvailabilityHistory } from "../../api/availabilityHistory";
import { useServerHistory } from "../../hooks/useServerHistory";
import { InlineMessage } from "../status/InlineMessage";
import { AvailabilityHistory } from "./AvailabilityHistory";

// Only completed five-minute buckets are available. Never extend the last bar
// to match the live status when historical observations are missing.
export function ServerUptimeHistory({ serverID }: { serverID: string }) {
  const { t } = useTranslation();
  const title = useId();
  const result = useServerHistory(serverID, readAvailabilityHistory, 300_000);
  return (
    <section
      className="resource-graph console-panel page-inset"
      aria-labelledby={title}
    >
      <header className="resource-graph-header">
        <h2 id={title}>{t("uptimeHistory.title")}</h2>
      </header>
      {result?.failed && (
        <InlineMessage tone="info" role="status">
          {result.error ?? t("uptimeHistory.unavailable")}
        </InlineMessage>
      )}
      {result?.history ? (
        <AvailabilityHistory history={result.history} showSummary />
      ) : (
        !result && (
          <p className="field-help" role="status">
            {t("uptimeHistory.loading")}
          </p>
        )
      )}
    </section>
  );
}
