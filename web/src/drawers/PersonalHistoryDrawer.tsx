import { formattingLocale } from "../i18n";
import { useTranslation } from "react-i18next";
import { ResourceDetailsDrawer } from "./ResourceDetailsDrawer";
import { Button } from "../components/forms/Button";
import { useResourceDetails } from "../hooks/useResourceDetails";
import { AuditOutcome } from "../components/activity/AuditOutcome";
import { AuditTargetMetadata } from "../components/activity/AuditTargetMetadata";
import { readPersonalHistory } from "../api/fleetHistory";
export function PersonalHistoryDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const { data, error, refresh } = useResourceDetails(readPersonalHistory);
  return (
    <ResourceDetailsDrawer
      title={t("fleet.history")}
      description={t("fleet.historyDescription")}
      onClose={onClose}
      loading={!data && !error}
      error={error}
    >
      {data && (
        <>
          <p className="page-inset">
            {data.retention_days
              ? t("fleet.retention", { days: data.retention_days })
              : t("fleet.noExpiry")}
          </p>
          {data.items.length ? (
            <div className="table-container">
              <table
                className="data-table table-compact"
                aria-label={t("fleet.history")}
              >
                <thead>
                  <tr>
                    {(["time", "action", "target", "outcome"] as const).map(
                      (k) => (
                        <th key={k}>{t(`auditPage.${k}`)}</th>
                      ),
                    )}
                  </tr>
                </thead>
                <tbody>
                  {data.items.map((a) => (
                    <tr key={a.id}>
                      <td>
                        {new Date(a.created_at * 1000).toLocaleString(
                          formattingLocale(),
                        )}
                      </td>
                      <td>{a.action}</td>
                      <td>
                        {a.target || "—"}
                        <AuditTargetMetadata item={a} />
                      </td>
                      <td>
                        <AuditOutcome outcome={a.outcome} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="page-inset">{t("fleet.noHistory")}</p>
          )}
        </>
      )}
      <Button
        className="page-inset"
        disabled={!data && !error}
        onClick={refresh}
      >
        {t("common.refresh")}
      </Button>
    </ResourceDetailsDrawer>
  );
}
