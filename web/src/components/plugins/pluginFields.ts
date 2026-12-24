import type { Plugin, PluginManifest, PluginSetting } from "../../api/plugins";
import i18n from "../../i18n";

export const authClientIDKey = "_auth_client_id";
export const authClientSecretKey = "_auth_client_secret";
export const webhookKey = "_webhook_secret";

export function hasServerTriggers({ actions, permissions }: PluginManifest) {
  return (
    !!actions?.length ||
    !!permissions?.some((permission) => permission.startsWith("events."))
  );
}

export function usesServerScope({ manifest, server_ids }: Plugin) {
  // Keep grants retained from a previous package visible and editable.
  return (
    !!server_ids?.length ||
    (!manifest.pages?.length && !manifest.auth_provider) ||
    !!manifest.pages?.some((page) => page.location === "server") ||
    hasServerTriggers(manifest)
  );
}

// Campfire manages these credentials outside the plugin's own settings.
export function campfireFields(manifest: PluginManifest): PluginSetting[] {
  const fields: PluginSetting[] = [];
  if (manifest.auth_provider) {
    fields.push(
      {
        key: authClientIDKey,
        type: "string",
        required: true,
        label: i18n.t("plugins.authClientID"),
        description: i18n.t("plugins.authClientIDHelp"),
      },
      {
        key: authClientSecretKey,
        type: "secret",
        label: i18n.t("plugins.authClientSecret"),
        description: i18n.t("plugins.authClientSecretHelp"),
      },
    );
  }
  if (manifest.actions?.some(({ triggers }) => triggers.includes("webhook"))) {
    fields.push({
      key: webhookKey,
      type: "secret",
      required: true,
      label: i18n.t("plugins.webhookKey"),
      description: i18n.t("plugins.webhookKeyHelp"),
    });
  }
  return fields;
}

export function pluginFields(manifest: PluginManifest): PluginSetting[] {
  return [...campfireFields(manifest), ...(manifest.settings ?? [])];
}
