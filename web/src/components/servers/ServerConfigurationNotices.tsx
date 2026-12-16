import { useTranslation } from "react-i18next";
import type { RuntimeStatus } from "../../api/runtime";
import type { Server } from "../../api/servers";
import { serverUpdates, updateLabels } from "./serverUpdates";

export function ServerConfigurationNotices({
  server,
  status,
}: {
  server: Server | undefined;
  status: RuntimeStatus | undefined;
}) {
  const { t } = useTranslation();
  const updates = serverUpdates(server, status);
  if (!updates.length) return null;
  const labels = updates.map((update) => (
    <span key={update} className="row-description server-configuration-notice">
      {t(updateLabels[update])}
    </span>
  ));
  if (updates.length === 1) return labels;
  return (
    <details className="row-description server-configuration-notice">
      <summary>
        {t("serverOperationsPage.pendingCount", { count: updates.length })}
      </summary>
      {labels}
    </details>
  );
}
