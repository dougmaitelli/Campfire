import type { Plugin, PluginManifest, PluginSetting } from "../../api/plugins";
import i18n from "../../i18n";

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
    !manifest.pages?.length ||
    manifest.pages.some((page) => page.location === "server") ||
    hasServerTriggers(manifest)
  );
}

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
