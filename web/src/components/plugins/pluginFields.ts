import type { PluginManifest, PluginSetting } from "../../api/plugins";
import i18n from "../../i18n";

export const webhookKey = "_webhook_secret";

// This setting belongs to Campfire, not to the package or guest.
export function webhookField(
  manifest: PluginManifest,
): PluginSetting | undefined {
  if (!manifest.actions?.some(({ triggers }) => triggers.includes("webhook")))
    return;
  return {
    key: webhookKey,
    type: "secret",
    required: true,
    label: i18n.t("plugins.webhookKey"),
    description: i18n.t("plugins.webhookKeyHelp"),
  };
}

export function pluginFields(manifest: PluginManifest): PluginSetting[] {
  const settings = manifest.settings ?? [];
  const webhook = webhookField(manifest);
  return webhook ? [webhook, ...settings] : settings;
}
