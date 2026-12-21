import { useTranslation } from "react-i18next";
import type { SchedulePluginSelection } from "../../hooks/useSchedulePlugin";
import { Button } from "../forms/Button";
import { FormField } from "../forms/FormField";
import { Select } from "../forms/Select";
import { ContentState } from "../layout/ContentState";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { PluginActionField } from "../plugins/PluginActionField";
import { InlineMessage } from "../status/InlineMessage";

export function SchedulePluginFields({
  selection,
  disabled,
  onUseCron,
}: {
  selection: SchedulePluginSelection;
  disabled: boolean;
  onUseCron: ((expression: string) => void) | undefined;
}) {
  const { t } = useTranslation();
  const { options, error, refresh, plugin, action, stale } = selection;
  if (!options?.length)
    return (
      <ContentState
        compact
        resource={t("common.plugins")}
        loading={!error && !options}
        error={error}
        onRetry={refresh}
        emptyMessage={t("scheduleDrawer.noPlugins")}
        emptyDescription={t("scheduleDrawer.pluginScope")}
        emptyAction={
          <Button disabled={disabled} onClick={refresh}>
            {t("common.refresh")}
          </Button>
        }
      />
    );
  const suggestion = action?.suggested_cron;
  return (
    <>
      {stale && (
        <InlineMessage tone="warning">
          {t("scheduleDrawer.pluginChanged")}
        </InlineMessage>
      )}
      <FormField
        label={t("plugins.plugin")}
        labelAction={{ label: t("common.refresh"), onClick: refresh, disabled }}
      >
        <Select
          value={plugin?.plugin_id ?? ""}
          disabled={disabled}
          onValueChange={selection.selectPlugin}
        >
          <option value="" disabled>
            {t("scheduleDrawer.choosePlugin")}
          </option>
          {options.map(({ plugin_id, plugin_name }) => (
            <option key={plugin_id} value={plugin_id}>
              {plugin_name} ({plugin_id})
            </option>
          ))}
        </Select>
      </FormField>
      {plugin && (
        <>
          <PluginActionField
            actions={plugin.actions}
            value={action}
            disabled={disabled}
            onChange={selection.selectAction}
          />
          <DetailsList>
            <DetailItem label={t("plugins.digest")}>
              <code>{plugin.plugin_digest}</code>
            </DetailItem>
          </DetailsList>
        </>
      )}
      {action && !action.triggers.includes("manual") && (
        <p className="field-help">
          {t(
            action.triggers.includes("webhook")
              ? "scheduleDrawer.scheduleOrWebhook"
              : "scheduleDrawer.scheduleOnly",
          )}
        </p>
      )}
      {suggestion && onUseCron && (
        <div className="form-inline page-inset">
          <Button
            size="small"
            disabled={disabled}
            onClick={() => onUseCron(suggestion)}
          >
            {t("scheduleDrawer.useSuggestedCron", { cron: suggestion })}
          </Button>
        </div>
      )}
    </>
  );
}
