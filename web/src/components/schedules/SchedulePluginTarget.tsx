import { useTranslation } from "react-i18next";
import type { Execution, Schedule } from "../../api/activity";
import { ExecutionState, ScheduleAction } from "../../contracts/domains";

export function SchedulePluginTarget({ item }: { item: Schedule | Execution }) {
  const { t } = useTranslation();
  if (item.action !== ScheduleAction.Plugin) return null;
  return (
    <span className="row-id">
      {item.plugin_id} / {item.plugin_action}
      {item.plugin_digest && (
        <span title={`${t("plugins.digest")}: ${item.plugin_digest}`}>
          {" · "}
          {item.plugin_digest.slice(0, 12)}
        </span>
      )}
      {"schedule_id" in item && item.state !== ExecutionState.Skipped && (
        <span className="row-id">{`action:${item.id}`}</span>
      )}
    </span>
  );
}
