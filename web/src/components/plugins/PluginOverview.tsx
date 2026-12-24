import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  checkPluginUpdate,
  downloadPluginUpdate,
  previewPlugin,
  setPluginUpdateChecks,
  type Plugin,
  type PluginPreview,
  type PluginUpdate,
} from "../../api/plugins";
import { formattingLocale } from "../../i18n";
import { Button } from "../forms/Button";
import { CheckboxField } from "../forms/CheckboxField";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { InlineMessage } from "../status/InlineMessage";
import { PluginMetadata } from "./PluginAccess";
import { PluginStatus, PluginUpdateStatus } from "./PluginStatus";

export interface PluginDownload extends PluginPreview {
  digest: string;
}

export type PluginReview = "update" | "rollback" | PluginDownload;

export interface PluginUpdateControls {
  status: PluginUpdate | undefined;
  checking: boolean;
  onChange: (status: PluginUpdate) => void;
}

export function PluginOverview({
  plugin,
  updates,
  disabled,
  perform,
  onReview,
}: {
  plugin: Plugin;
  updates: PluginUpdateControls;
  disabled: boolean;
  perform: (work: () => Promise<void>) => Promise<void>;
  onReview: (review: PluginReview) => void;
}) {
  const { t } = useTranslation();
  const helpID = useId();
  const { status, checking, onChange } = updates;
  const { manifest, revision } = plugin;
  const [pending, setPending] = useState<"check" | "review">();

  async function request(action: "check" | "review") {
    setPending(action);
    await perform(async () => {
      if (action === "check") {
        onChange(await checkPluginUpdate({ id: manifest.id, revision }));
      } else if (status?.digest) {
        const { digest } = status;
        const file = await downloadPluginUpdate(status, digest);
        const preview = await previewPlugin(file, manifest);
        onReview({ ...preview, digest });
      }
    });
    setPending(undefined);
  }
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
              <DetailItem label={t("plugins.updateURL")} id={`${helpID}-url`}>
                {manifest.update_url}
              </DetailItem>
              <DetailItem label={t("common.status")} aria-live="polite">
                {status ? (
                  <PluginUpdateStatus status={status} />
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
            {status && (
              <>
                <div className="page-inset">
                  <CheckboxField
                    aria-describedby={`${helpID} ${helpID}-url`}
                    disabled={disabled || checking}
                    checked={status.automatic}
                    onChange={(event) => {
                      const automatic = event.currentTarget.checked;
                      void perform(async () => {
                        onChange(
                          await setPluginUpdateChecks(status, automatic),
                        );
                      });
                    }}
                  >
                    {t("plugins.automatic")}
                  </CheckboxField>
                </div>
                <p id={helpID} className="field-help">
                  {t("plugins.automaticHelp")}
                </p>
              </>
            )}
            <div className="form-inline page-inset">
              <Button
                disabled={disabled || checking}
                loading={pending === "check"}
                loadingLabel={t("plugins.checkingUpdates")}
                onClick={() => void request("check")}
              >
                {t("plugins.checkNow")}
              </Button>
              {status?.available && !status.error && (
                <Button
                  variant="primary"
                  disabled={disabled || checking || !status.digest}
                  loading={pending === "review"}
                  loadingLabel={t("plugins.downloading")}
                  onClick={() => void request("review")}
                >
                  {t("plugins.reviewUpdate")}
                </Button>
              )}
            </div>
          </>
        )}
      </section>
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
