import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { Plugin, PluginManifest, PluginSetting } from "../../api/plugins";
import type { ConfigurationChange } from "../../utils/serverConfigurationChanges";
import { DetailItem, DetailsList } from "../layout/DetailsList";
import { InlineMessage } from "../status/InlineMessage";
import {
  authClientIDKey,
  authClientSecretKey,
  pluginFields,
  webhookKey,
} from "./pluginFields";

export function PluginSettingChanges({
  plugin,
  target,
}: {
  plugin: Plugin;
  target: PluginManifest;
}) {
  const { t } = useTranslation();
  const next = new Map(pluginFields(target).map((field) => [field.key, field]));
  const changes: ReactNode[] = [];
  const lost: string[] = [];
  const issuerChanged =
    plugin.manifest.auth_provider?.issuer !== target.auth_provider?.issuer;
  const lostCredentials: string[] = [];

  function definition(field: PluginSetting) {
    return (
      <>
        {field.label && <strong>{field.label} · </strong>}
        <code>{field.type}</code> ·{" "}
        {t(
          field.required
            ? "plugins.settingRequired"
            : "plugins.settingOptional",
        )}
        {field.description && <div>{field.description}</div>}
      </>
    );
  }

  function add(
    field: PluginSetting,
    change: ConfigurationChange,
    before?: PluginSetting,
  ) {
    changes.push(
      <DetailItem
        key={field.key}
        label={<code>{field.key}</code>}
        change={change}
      >
        {definition(field)}
        {before && (
          <div className="row-id">
            {t("plugins.previousSetting")}: {definition(before)}
          </div>
        )}
      </DetailItem>,
    );
  }

  for (const before of pluginFields(plugin.manifest)) {
    const { key } = before;
    const after = next.get(key);
    next.delete(key);
    const saved =
      before.type === "secret"
        ? plugin.configured_secrets?.includes(key)
        : plugin.settings && Object.hasOwn(plugin.settings, key);
    // Credentials belong to the issuer even when both field definitions match.
    if (
      saved &&
      issuerChanged &&
      (key === authClientIDKey || key === authClientSecretKey)
    )
      lostCredentials.push(before.label ?? key);
    else if (saved && before.type !== after?.type)
      lost.push(key === webhookKey ? t("plugins.webhookKey") : key);

    if (
      after &&
      before.type === after.type &&
      !!before.required === !!after.required &&
      before.label === after.label &&
      before.description === after.description
    )
      continue;

    if (after) add(after, "changed", before);
    else add(before, "removed");
  }
  for (const field of next.values()) add(field, "added");

  return (
    <>
      {!!lostCredentials.length && (
        <InlineMessage tone="warning" role="alert">
          {t("plugins.lostAuthSettings", { keys: lostCredentials.join(", ") })}
        </InlineMessage>
      )}
      {!!lost.length && (
        <InlineMessage tone="warning" role="alert">
          {t("plugins.lostSettings", { keys: lost.join(", ") })}
        </InlineMessage>
      )}
      {!!changes.length && (
        <section aria-label={t("plugins.settingChanges")}>
          <h3 className="page-inset">{t("plugins.settingChanges")}</h3>
          <DetailsList>{changes}</DetailsList>
        </section>
      )}
    </>
  );
}
