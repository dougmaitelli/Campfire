import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  installPlugin,
  previewPlugin,
  rollbackPlugin,
  updatePlugin,
  type Plugin,
  type PluginManifest,
} from "../api/plugins";
import { Button } from "../components/forms/Button";
import { FormField } from "../components/forms/FormField";
import { Drawer } from "../components/layout/Drawer";
import {
  PluginAccess,
  PluginMetadata,
} from "../components/plugins/PluginAccess";
import { pluginFields, webhookKey } from "../components/plugins/pluginFields";
import { InlineMessage } from "../components/status/InlineMessage";
import { usePluginAction } from "../hooks/usePluginAction";
import { useNavigationGuard } from "../hooks/useNavigationGuard";

export function PluginPackageDrawer({
  plugin,
  rollback = false,
  conflict,
  onConflict,
  onClose,
  onSaved,
}: {
  plugin?: Plugin;
  rollback?: boolean;
  conflict?: string | undefined;
  onConflict?: () => Promise<void>;
  onClose: () => void;
  onSaved: (plugin: Plugin) => void;
}) {
  const { t } = useTranslation();
  const { busy, error, perform } = usePluginAction(onConflict);
  const [preview, setPreview] = useState<{
    file: File;
    manifest: PluginManifest;
  }>();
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
  const targetFields = target && pluginFields(target);
  const lostKeys =
    plugin && targetFields
      ? pluginFields(plugin.manifest)
          .filter(
            ({ key, type }) =>
              (type === "secret"
                ? plugin.configured_secrets?.includes(key)
                : plugin.settings && Object.hasOwn(plugin.settings, key)) &&
              !targetFields.some(
                (field) => field.key === key && field.type === type,
              ),
          )
          .map(({ key }) =>
            key === webhookKey ? t("plugins.webhookKey") : key,
          )
      : undefined;

  async function inspect(file: File) {
    setPreview(undefined);
    if (file.size > 16 * 1024 * 1024) throw new Error(t("plugins.tooLarge"));
    const manifest = await previewPlugin(file);
    if (current && manifest.id !== current.id)
      throw new Error(t("plugins.wrongID", { id: current.id }));
    if (
      current &&
      manifest.version.localeCompare(current.version, "en", {
        numeric: true,
      }) <= 0
    )
      throw new Error(t("plugins.notNewer", { version: current.version }));
    setPreview({ file, manifest });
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
      description={
        rollback ? t("plugins.rollbackHelp") : t("plugins.uploadHelp")
      }
      busy={busy}
      onClose={onClose}
      footerLeft={
        <Button disabled={busy} onClick={onClose}>
          {t("common.cancel")}
        </Button>
      }
      footerRight={
        <Button
          variant="primary"
          loading={busy}
          disabled={!!conflict || !nextVersion}
          onClick={() => void perform(apply)}
        >
          {title}
        </Button>
      }
    >
      <div className="panel-content form-stack">
        {!rollback && (
          <FormField label={t("plugins.package")}>
            <input
              type="file"
              accept=".campfire-plugin"
              disabled={busy || !!conflict}
              onChange={(event) => {
                const file = event.currentTarget.files?.[0];
                if (file) void perform(() => inspect(file));
                else setPreview(undefined);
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
        {!!lostKeys?.length && (
          <InlineMessage tone="warning" role="alert">
            {t("plugins.lostSettings", { keys: lostKeys.join(", ") })}
          </InlineMessage>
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
