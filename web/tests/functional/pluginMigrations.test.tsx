import { readFileSync } from "node:fs";
import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import type { Plugin, PluginManifest } from "../../src/api/plugins";
import { PluginSettingChanges } from "../../src/components/plugins/PluginSettingChanges";
import i18n from "../../src/i18n";
import type { ConfigurationChange } from "../../src/utils/serverConfigurationChanges";

type Definition = Pick<
  PluginManifest,
  "permissions" | "auth_provider" | "actions" | "settings"
>;
const examples: {
  name: string;
  before: Definition;
  after: Definition;
  settings: Plugin["settings"];
  configured_secrets: string[];
  lost_credentials: string[];
  lost_settings: string[];
  changes: Record<string, ConfigurationChange>;
}[] = JSON.parse(
  readFileSync(
    "../backend/internal/campfire/service/testdata/plugin_migrations.json",
    "utf8",
  ),
);

test.each(examples)("$name", (example) => {
  const identity = {
    schema: 1,
    api_version: 1,
    id: "example.migration",
    name: "Migration",
    description: "",
    author: "",
  };
  const plugin: Plugin = {
    manifest: { ...identity, version: "1.0.0", ...example.before },
    state: "disabled",
    revision: "installed",
    digest: "original",
    failures: 0,
    updated_at: 1,
    settings: example.settings,
    configured_secrets: example.configured_secrets,
  };
  const target = { ...identity, version: "2.0.0", ...example.after };
  const { container } = render(
    <PluginSettingChanges plugin={plugin} target={target} />,
  );

  const labels: Record<string, string> = {
    _auth_client_id: i18n.t("plugins.authClientID"),
    _auth_client_secret: i18n.t("plugins.authClientSecret"),
    _webhook_secret: i18n.t("plugins.webhookKey"),
  };
  const label = (key: string) => labels[key] ?? key;
  const warnings = [];
  if (example.lost_credentials.length)
    warnings.push(
      i18n.t("plugins.lostAuthSettings", {
        keys: example.lost_credentials.map(label).join(", "),
      }),
    );
  if (example.lost_settings.length)
    warnings.push(
      i18n.t("plugins.lostSettings", {
        keys: example.lost_settings.map(label).join(", "),
      }),
    );
  expect(screen.queryAllByRole("alert").map((el) => el.textContent)).toEqual(
    warnings,
  );
  expect(screen.queryAllByRole("term").map((el) => el.textContent)).toEqual(
    Object.entries(example.changes).map(
      ([key, change]) => key + i18n.t(`changes.${change}`),
    ),
  );
  for (const value of Object.values(example.settings))
    expect(container.textContent).not.toContain(String(value));
});
