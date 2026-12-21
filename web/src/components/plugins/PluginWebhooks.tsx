import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  pluginWebhookURL,
  type Plugin,
  type PluginAction,
} from "../../api/plugins";
import type { Server } from "../../api/servers";
import { CopyableText } from "../forms/CopyableText";
import { FormField } from "../forms/FormField";
import { Select } from "../forms/Select";
import { DetailsList, DetailItem } from "../layout/DetailsList";

export function PluginWebhooks({
  plugin,
  actions,
  servers,
}: {
  plugin: Plugin;
  actions: PluginAction[];
  servers: Server[];
}) {
  const { t } = useTranslation();
  const [selected, setSelected] = useState("");
  const granted = servers.filter(({ id }) => plugin.server_ids?.includes(id));
  const server = granted.find(({ id }) => id === selected) ?? granted[0];
  return (
    <section className="form-stack" aria-label={t("plugins.webhooks")}>
      <h3 className="page-inset">{t("plugins.webhooks")}</h3>
      <p className="field-help">
        {t(server ? "plugins.webhookHelp" : "plugins.noScope")}
      </p>
      {server && (
        <>
          <FormField label={t("plugins.webhookServer")}>
            <Select value={server.id} onValueChange={setSelected}>
              {granted.map(({ id, name }) => (
                <option key={id} value={id}>
                  {name} ({id})
                </option>
              ))}
            </Select>
          </FormField>
          <DetailsList>
            {actions.map(({ id, name }) => (
              <DetailItem key={id} label={`${name} (${id})`}>
                <CopyableText
                  value={pluginWebhookURL(plugin.manifest.id, id, server.id)}
                  copyLabel={t("statusPages.copyURL", { title: id })}
                  copiedLabel={t("statusPages.copied", { title: id })}
                  failedLabel={t("statusPages.copyFailed")}
                />
              </DetailItem>
            ))}
          </DetailsList>
        </>
      )}
    </section>
  );
}
