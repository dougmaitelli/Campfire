import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  runPluginAction,
  type Plugin,
  type PluginAction,
} from "../../api/plugins";
import type { Server } from "../../api/servers";
import { Button } from "../forms/Button";
import { FormField } from "../forms/FormField";
import { Select } from "../forms/Select";
import { InlineMessage } from "../status/InlineMessage";
import { PluginActionField } from "./PluginActionField";

export function PluginManualRun({
  plugin,
  actions,
  servers,
  disabled,
  perform,
}: {
  plugin: Plugin;
  actions: PluginAction[];
  servers: Server[];
  disabled: boolean;
  perform: (work: () => Promise<void>) => Promise<void>;
}) {
  const { t } = useTranslation();
  const [actionID, setActionID] = useState("");
  const [serverID, setServerID] = useState("");
  const [queued, setQueued] = useState(false);
  const granted = servers.filter(({ id }) => plugin.server_ids?.includes(id));
  const server = granted.find(({ id }) => id === serverID);
  const action = actions.find(({ id }) => id === actionID);
  if (!granted.length)
    return <InlineMessage tone="info">{t("plugins.noScope")}</InlineMessage>;

  async function run() {
    if (!action || !server) return;
    setQueued(false);
    await runPluginAction(plugin, action.id, server.id);
    setQueued(true);
  }

  return (
    <section className="form-stack" aria-label={t("plugins.runAction")}>
      <h3 className="page-inset">{t("plugins.runAction")}</h3>
      <FormField label={t("common.server")}>
        <Select
          value={server?.id ?? ""}
          disabled={disabled}
          onValueChange={(id) => {
            setQueued(false);
            setServerID(id);
          }}
        >
          <option value="" disabled>
            {t("plugins.chooseServer")}
          </option>
          {granted.map(({ id, name }) => (
            <option key={id} value={id}>
              {name} ({id})
            </option>
          ))}
        </Select>
      </FormField>
      <PluginActionField
        actions={actions}
        value={action}
        disabled={disabled}
        onChange={(id) => {
          setQueued(false);
          setActionID(id);
        }}
      />
      <div className="form-inline page-inset">
        <Button
          disabled={disabled || !action || !server}
          onClick={() => void perform(run)}
        >
          {t("schedulesPage.runNow")}
        </Button>
      </div>
      {queued && (
        <InlineMessage tone="info">{t("plugins.queued")}</InlineMessage>
      )}
    </section>
  );
}
