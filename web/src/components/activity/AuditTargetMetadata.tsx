import { useTranslation } from "react-i18next";
import type { AuditEvent } from "../../api/activity";

export function AuditTargetMetadata({
  item,
}: {
  item: Pick<AuditEvent, "plugin_id" | "operation_id">;
}) {
  const { t } = useTranslation();
  return (
    <>
      {item.plugin_id && (
        <div className="field-help">
          {t("auditPage.pluginReference", { id: item.plugin_id })}
        </div>
      )}
      {item.operation_id && (
        <div className="field-help">
          {t("auditPage.operationReference", { id: item.operation_id })}
        </div>
      )}
    </>
  );
}
