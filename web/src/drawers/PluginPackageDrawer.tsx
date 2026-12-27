import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  installPlugin,
  previewPlugin,
  rollbackPlugin,
  updatePlugin,
  type Plugin,
  type PluginPreview,
} from "../api/plugins";
import { Button } from "../components/forms/Button";
import { FormField } from "../components/forms/FormField";
import { DetailsList, DetailItem } from "../components/layout/DetailsList";
import { Drawer } from "../components/layout/Drawer";
import {
  PluginAccess,
  PluginMetadata,
} from "../components/plugins/PluginAccess";
import { PluginSettingChanges } from "../components/plugins/PluginSettingChanges";
import type { PluginDownload } from "../components/plugins/usePluginUpdateActions";
import { InlineMessage } from "../components/status/InlineMessage";
import { usePluginAction } from "../hooks/usePluginAction";
import { useNavigationGuard } from "../hooks/useNavigationGuard";

export function PluginPackageDrawer({
  plugin,
  rollback = false,
  download,
  onDisable,
  conflict,
  onConflict,
  onClose,
  onSaved,
}: {
  plugin?: Plugin;
  rollback?: boolean;
  download?: PluginDownload | undefined;
  onDisable?: () => void;
  conflict?: string | undefined;
  onConflict?: () => Promise<void>;
  onClose: () => void;
  onSaved: (plugin: Plugin) => void;
}) {
  const { t } = useTranslation();
  const { busy, error, perform } = usePluginAction(onConflict);
  const [upload, setUpload] = useState<PluginPreview>();
  const preview = download ?? upload;
  const enabled = plugin?.state === "enabled";
  useNavigationGuard(true, busy, false);
  const current = plugin?.manifest;
  const title = t(
    rollback
      ? "plugins.rollback"
      : current
        ? "plugins.update"
        : "plugins.install",
  );
  const target = rollback ? plugin?.previous_manifest : preview?.manifest;
  const nextVersion = target?.version;

  async function inspect(file: File) {
    setUpload(undefined);
    setUpload(await previewPlugin(file, current));
  }

  async function apply() {
    if (rollback && plugin) onSaved(await rollbackPlugin(plugin));
    else if (preview)
      onSaved(
        plugin
          ? await updatePlugin(plugin, preview.file)
          : await installPlugin(preview.file),
      );
  }

  return (
    <Drawer
      title={title}
      description={t(
        rollback
          ? "plugins.rollbackHelp"
          : download
            ? "plugins.reviewHelp"
            : "plugins.uploadHelp",
      )}
      busy={busy}
      onClose={onClose}
      footerLeft={
        <Button disabled={busy} onClick={onClose}>
          {t("common.cancel")}
        </Button>
      }
      footerRight={
        enabled ? (
          <Button disabled={!!conflict} onClick={onDisable}>
            {t("plugins.disable")}
          </Button>
        ) : (
          <Button
            variant="primary"
            loading={busy}
            disabled={!!conflict || !nextVersion}
            onClick={() => void perform(apply)}
          >
            {title}
          </Button>
        )
      }
    >
      <div className="panel-content form-stack">
        {!rollback && !download && (
          <FormField label={t("plugins.package")}>
            <input
              type="file"
              accept=".campfire-plugin"
              disabled={busy || !!conflict}
              onChange={(event) => {
                const file = event.currentTarget.files?.[0];
                if (file) void perform(() => inspect(file));
                else setUpload(undefined);
              }}
            />
          </FormField>
        )}
        {conflict ? (
          <InlineMessage>{conflict}</InlineMessage>
        ) : (
          error && <InlineMessage>{error}</InlineMessage>
        )}
        {current && nextVersion && (
          <InlineMessage tone="info">
            {t("plugins.versionChange", {
              id: current.id,
              from: current.version,
              to: nextVersion,
            })}
          </InlineMessage>
        )}
        {enabled && (
          <InlineMessage tone="warning">
            {t("plugins.disableToUpdate")}
          </InlineMessage>
        )}
        {download && (
          <DetailsList>
            <DetailItem label={t("plugins.digest")}>
              <code>{download.digest}</code>
            </DetailItem>
          </DetailsList>
        )}
        {current &&
          target?.update_url &&
          target.update_url !== current.update_url && (
            <InlineMessage tone="warning">
              {t("plugins.sourceChanged")}
            </InlineMessage>
          )}
        {plugin && target && (
          <PluginSettingChanges plugin={plugin} target={target} />
        )}
        {target && (
          <>
            <PluginMetadata manifest={target} current={current} />
            <PluginAccess manifest={target} current={current} />
          </>
        )}
        {nextVersion && (
          <InlineMessage tone="warning">
            {t("plugins.disabledAfterInstall")}
          </InlineMessage>
        )}
      </div>
    </Drawer>
  );
}
