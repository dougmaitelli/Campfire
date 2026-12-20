import { useTranslation } from "react-i18next";
import type { Plugin } from "../../api/plugins";
import { formattingLocale } from "../../i18n";
import { Button } from "../forms/Button";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { InlineMessage } from "../status/InlineMessage";
import { PluginMetadata } from "./PluginAccess";
import { PluginStatus } from "./PluginStatus";

export type PluginReview = "update" | "rollback";

export function PluginOverview({
  plugin,
  disabled,
  onReview,
}: {
  plugin: Plugin;
  disabled: boolean;
  onReview: (review: PluginReview) => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      {plugin.error && <InlineMessage>{plugin.error}</InlineMessage>}
      <DetailsList>
        <DetailItem label={t("common.status")}>
          <PluginStatus state={plugin.state} />
        </DetailItem>
        <DetailItem label={t("plugins.failures")}>{plugin.failures}</DetailItem>
        <DetailItem label={t("plugins.updated")}>
          {new Date(plugin.updated_at * 1000).toLocaleString(
            formattingLocale(),
          )}
        </DetailItem>
      </DetailsList>
      <PluginMetadata manifest={plugin.manifest} />
      <DetailsList>
        <DetailItem label={t("plugins.digest")}>
          <code>{plugin.digest}</code>
        </DetailItem>
        {plugin.previous_manifest && (
          <DetailItem label={t("plugins.previous")}>
            {plugin.previous_manifest.version}
          </DetailItem>
        )}
      </DetailsList>
      {plugin.state === "enabled" ? (
        <p className="field-help">{t("plugins.disableFirst")}</p>
      ) : (
        <div className="form-inline page-inset">
          <Button disabled={disabled} onClick={() => onReview("update")}>
            {t("plugins.update")}
          </Button>
          {plugin.previous_manifest && (
            <Button disabled={disabled} onClick={() => onReview("rollback")}>
              {t("plugins.rollback")}
            </Button>
          )}
        </div>
      )}
    </>
  );
}
