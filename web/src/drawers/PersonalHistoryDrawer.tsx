import { formattingLocale } from "../i18n";
import { useTranslation } from "react-i18next";
import { Drawer } from "../components/layout/Drawer";
import { Button } from "../components/forms/Button";
import { ReadSnapshot } from "../components/status/ReadSnapshot";
import { AuditOutcome } from "../components/activity/AuditOutcome";
import { readPersonalHistory } from "../api/fleetHistory";
export function PersonalHistoryDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  return (
    <Drawer
      title={t("fleet.history")}
      description={t("fleet.historyDescription")}
      onClose={onClose}
      busy={false}
      footerLeft={<Button onClick={onClose}>{t("common.close")}</Button>}
      footerRight={null}
    >
      <div className="panel-content">
        <ReadSnapshot load={readPersonalHistory}>
          {(data) => (
            <>
              <p>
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
                          <td>{a.target || "—"}</td>
                          <td>
                            <AuditOutcome outcome={a.outcome} />
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : (
                <p>{t("fleet.noHistory")}</p>
              )}
            </>
          )}
        </ReadSnapshot>
      </div>
    </Drawer>
  );
}
