import { useTranslation } from "react-i18next";
import type { Plugin, PluginRun } from "../../api/plugins";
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
  uncertain: "warning",
  failed: "negative",
  cancelled: "neutral",
};

export function PluginStatus({ state }: { state: State }) {
  const { t } = useTranslation();
  return (
    <StatusPill tone={tones[state]}>{t(`plugins.states.${state}`)}</StatusPill>
  );
}
