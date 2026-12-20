import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  isScheduleConflict,
  setScheduleEnabled,
  type Schedule,
} from "../../api/activity";
import { ToggleSwitch } from "../forms/ToggleSwitch";

export function ScheduleToggle({
  schedule,
  disabled = false,
  onRefresh,
  onError,
}: {
  schedule: Schedule;
  disabled?: boolean;
  onRefresh: () => Promise<void>;
  onError: (message: string | null) => void;
}) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  async function toggle(enabled: boolean) {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    onError(null);
    try {
      await setScheduleEnabled(schedule, enabled);
      // A delayed PATCH can predate a poll or another row's conflict refresh.
      await onRefresh();
    } catch (cause) {
      if (isScheduleConflict(cause)) {
        onError(t("schedulesPage.changed"));
        await onRefresh();
        return;
      }
      onError(
        cause instanceof Error
          ? cause.message
          : t("scheduleToggle.unableToSave"),
      );
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <ToggleSwitch
      aria-label={t("scheduleToggle.enabled", { name: schedule.name })}
      aria-busy={busy}
      checked={schedule.enabled}
      disabled={disabled || busy}
      onChange={(event) => void toggle(event.target.checked)}
    />
  );
}
