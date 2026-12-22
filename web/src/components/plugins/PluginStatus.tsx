import { useTranslation } from "react-i18next";
import type { Plugin, PluginRun, PluginUpdate } from "../../api/plugins";
import { StatusPill, type StatusTone } from "../status/StatusPill";

type State = Plugin["state"] | PluginRun["state"];
const tones: Record<State, StatusTone> = {
  enabled: "positive",
  disabled: "neutral",
  installed: "neutral",
  faulted: "negative",
  pending: "pending",
  running: "pending",
  sending: "pending",
  delivered: "positive",
  failed: "negative",
  cancelled: "neutral",
};

export function PluginStatus({ state }: { state: State }) {
  const { t } = useTranslation();
  return (
    <StatusPill tone={tones[state]}>{t(`plugins.states.${state}`)}</StatusPill>
  );
}

export function PluginUpdateStatus({ status }: { status: PluginUpdate }) {
  const { t } = useTranslation();
  if (status.error)
    return <StatusPill tone="negative">{t("plugins.checkFailed")}</StatusPill>;
  if (status.available)
    return (
      <strong>{t("plugins.available", { version: status.version })}</strong>
    );
  return t(status.checked_at ? "plugins.upToDate" : "plugins.neverChecked");
}
