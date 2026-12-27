import { useTranslation } from "react-i18next";
import type { Plugin, PluginUpdate } from "../../api/plugins";
import { formattingLocale } from "../../i18n";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { InlineMessage } from "../status/InlineMessage";
import { UpdateStatus } from "../status/UpdateStatus";
import { PluginMetadata } from "./PluginAccess";
import { PluginStatus } from "./PluginStatus";

export function PluginOverview({
  plugin,
  status,
}: {
  plugin: Plugin;
  status: PluginUpdate | undefined;
}) {
  const { t } = useTranslation();
  const { manifest } = plugin;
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
      <PluginMetadata
        manifest={manifest}
        installation={plugin}
        showUpdateURL={false}
      />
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
      <section
        className="form-stack form-stack-compact"
        aria-label={t("plugins.updates")}
      >
        <h3 className="page-inset">{t("plugins.updates")}</h3>
        {!manifest.update_url ? (
          <p className="field-help">{t("plugins.noSource")}</p>
        ) : (
          <>
            <DetailsList>
              <DetailItem label={t("plugins.updateURL")}>
                {manifest.update_url}
              </DetailItem>
              <DetailItem label={t("common.status")} aria-live="polite">
                {status?.available && !status.error ? (
                  <strong>
                    {t("plugins.available", { version: status.version })}
                  </strong>
                ) : status ? (
                  <UpdateStatus status={status} />
                ) : (
                  t("common.unavailable")
                )}
              </DetailItem>
              {!!status?.checked_at && (
                <DetailItem label={t("plugins.lastChecked")}>
                  {new Date(status.checked_at * 1000).toLocaleString(
                    formattingLocale(),
                  )}
                </DetailItem>
              )}
            </DetailsList>
            {status?.error && <InlineMessage>{status.error}</InlineMessage>}
          </>
        )}
      </section>
      {plugin.state === "enabled" && (
        <p className="field-help">{t("plugins.disableFirst")}</p>
      )}
    </>
  );
}
