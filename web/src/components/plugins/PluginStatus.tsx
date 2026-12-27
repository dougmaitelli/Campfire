import { useTranslation } from "react-i18next";
import type { Plugin, PluginRun, PluginUpdate } from "../../api/plugins";
import { InlineMessage } from "../status/InlineMessage";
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

export function PluginCheckResult({ status }: { status: PluginUpdate }) {
  const { t } = useTranslation();
  if (status.error) return <InlineMessage>{status.error}</InlineMessage>;
  if (status.available)
    return (
      <InlineMessage tone="info">
        {t("plugins.available", { version: status.version })}
      </InlineMessage>
    );
  return <InlineMessage tone="success">{t("common.upToDate")}</InlineMessage>;
}
