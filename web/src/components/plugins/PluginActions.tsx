import { useTranslation } from "react-i18next";
import type { PluginAction, PluginManifest } from "../../api/plugins";
import type { ConfigurationChange } from "../../utils/serverConfigurationChanges";
import { DetailItem } from "../layout/DetailsList";

function changed(action: PluginAction, previous: PluginAction) {
  return (
    action.name !== previous.name ||
    action.description !== previous.description ||
    action.suggested_cron !== previous.suggested_cron ||
    action.triggers.length !== previous.triggers.length ||
    action.triggers.some((kind) => !previous.triggers.includes(kind))
  );
}

export function PluginActions({
  manifest,
  current,
}: {
  manifest: PluginManifest;
  current?: PluginManifest | undefined;
}) {
  const { t } = useTranslation();
  function item(action: PluginAction, change?: ConfigurationChange) {
    return (
      <DetailItem key={action.id} label={t("plugins.action")} change={change}>
        <strong>{action.name}</strong> · <code>{action.id}</code>
        {action.description && <div>{action.description}</div>}
        <div>
          {action.triggers
            .map((kind) => t(`plugins.triggers.${kind}`))
            .join(" · ")}
        </div>
        {action.suggested_cron && (
          <div>
            {t("plugins.suggestedCron")}: <code>{action.suggested_cron}</code>
          </div>
        )}
      </DetailItem>
    );
  }
  return (
    <>
      {manifest.actions?.map((action) => {
        const previous = current?.actions?.find(({ id }) => id === action.id);
        if (!previous) return item(action, current ? "added" : undefined);
        return item(action, changed(action, previous) ? "changed" : undefined);
      })}
      {current?.actions?.map(
        (action) =>
          !manifest.actions?.some(({ id }) => id === action.id) &&
          item(action, "removed"),
      )}
    </>
  );
}
