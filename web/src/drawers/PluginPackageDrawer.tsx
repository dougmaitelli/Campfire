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
  const nextVersion = rollback
    ? plugin?.previous_version
    : preview?.manifest.version;

  const nextSettings = rollback
    ? plugin?.previous_settings
    : preview?.manifest.settings;
  const lostKeys =
    plugin && nextVersion
      ? plugin.manifest.settings
          ?.filter(
            ({ key, type }) =>
              (type === "secret"
                ? plugin.configured_secrets?.includes(key)
                : plugin.settings && Object.hasOwn(plugin.settings, key)) &&
              !nextSettings?.some(
                (field) => field.key === key && field.type === type,
              ),
          )
          .map(({ key }) => key)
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
        {preview && (
          <>
            <PluginMetadata manifest={preview.manifest} />
            <PluginAccess
              permissions={preview.manifest.permissions}
              hosts={preview.manifest.network?.hosts ?? []}
              subscriptions={preview.manifest.subscriptions}
              current={current}
            />
          </>
        )}
        {rollback && plugin && (
          <PluginAccess
            permissions={plugin.previous_permissions ?? []}
            hosts={plugin.previous_hosts ?? []}
            current={plugin.manifest}
          />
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
