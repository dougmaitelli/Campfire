import { useTranslation } from "react-i18next";
import type { useScheduleTiming } from "../../hooks/useScheduleTiming";
import { Checkbox } from "../forms/Checkbox";
import { DateTimeInput } from "../forms/DateTimeInput";
import { FormField } from "../forms/FormField";
import { CronField } from "./CronField";

interface TimingProps {
  timing: ReturnType<typeof useScheduleTiming>;
  disabled: boolean;
}

export function RecurringTimingFields({ timing, disabled }: TimingProps) {
  return (
    <CronField
      expression={timing.expression}
      timeZone={timing.timeZone}
      onChange={timing.setExpression}
      onTimeZoneChange={timing.setTimeZone}
      preview={timing.preview}
      disabled={disabled}
    />
  );
}

export function ScheduleTimingFields({ timing, disabled }: TimingProps) {
  const { t } = useTranslation();
  return (
    <>
      <FormField label={t("scheduleDrawer.recurring")}>
        <Checkbox
          aria-label={t("scheduleDrawer.recurring")}
          checked={!timing.once}
          disabled={disabled}
          onChange={(event) => timing.setOnce(!event.target.checked)}
        />
      </FormField>
      {timing.once ? (
        <FormField
          label={t("scheduleDrawer.runAt")}
          description={t(
            "scheduleDrawer.dateAndTimeInYourBrowserSLocalTimeZone",
          )}
        >
          <DateTimeInput
            value={timing.runAt}
            required
            disabled={disabled}
            onChange={(event) => timing.setRunAt(event.target.value)}
          />
        </FormField>
      ) : (
        <RecurringTimingFields timing={timing} disabled={disabled} />
      )}
    </>
  );
}
