import type { CronPreview } from "../../hooks/useCronPreview";
import i18n, { formattingLocale } from "../../i18n";
import { useTranslation } from "react-i18next";
import { Fieldset } from "../forms/Fieldset";
import { FormField } from "../forms/FormField";
import { TextInput } from "../forms/TextInput";
import { Select } from "../forms/Select";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";
import { useId } from "react";
import { cronPresets as presets } from "../../config/cronPresets";
import "./cron-field.css";

const fields = [
  i18n.t("cronField.minute"),
  i18n.t("cronField.hour"),
  i18n.t("cronField.day"),
  i18n.t("cronField.month"),
  i18n.t("cronField.weekday"),
];

export function CronField({
  expression,
  timeZone,
  onChange,
  onTimeZoneChange,
  preview,
  disabled,
}: {
  expression: string;
  timeZone: string;
  onChange: (value: string) => void;
  onTimeZoneChange: (value: string) => void;
  preview: CronPreview;
  disabled: boolean;
}) {
  const { t } = useTranslation();
  const id = useId();
  const normalized = expression.trim().replace(/\s+/g, " ");
  const tokens = normalized ? normalized.split(" ") : [];
  const zones = Array.from(
    new Set(
      [
        "UTC",
        Intl.DateTimeFormat().resolvedOptions().timeZone,
        timeZone,
        ...Intl.supportedValuesOf("timeZone"),
      ].filter(Boolean),
    ),
  );
  function format(timestamp: number) {
    try {
      return new Intl.DateTimeFormat(formattingLocale(), {
        timeZone,
        weekday: "short",
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
        timeZoneName: "short",
      }).format(new Date(timestamp * 1000));
    } catch {
      return new Date(timestamp * 1000).toISOString();
    }
  }
  return (
    <Fieldset className="form-stack" disabled={disabled}>
      <FormField label={t("cronField.cronSchedule")}>
        <TextInput
          id={`${id}-expression`}
          className="cron-expression"
          value={expression}
          maxLength={256}
          autoComplete="off"
          spellCheck={false}
          aria-describedby={`${id}-help ${id}-preview`}
          aria-invalid={preview.status === "error"}
          onChange={(event) => onChange(event.target.value)}
        />
      </FormField>
      <dl className="cron-fields" aria-label={t("cronField.cronFields")}>
        {fields.map((field, index) => (
          <div key={field}>
            <dt>{field}</dt>
            <dd>{tokens[index] ?? "—"}</dd>
          </div>
        ))}
      </dl>
      <div
        className="cron-presets"
        aria-label={t("cronField.fillCronSchedule")}
      >
        {presets.map((preset) => (
          <Button
            size="small"
            type="button"

            key={preset.value}
            aria-pressed={normalized === preset.value}
            onClick={() => onChange(preset.value)}
          >
            {preset.label}
          </Button>
        ))}
      </div>
      <p id={`${id}-help`} className="field-help">
        {t("cronField.useForAnyValueCommasForListsForRangesAnd")}
      </p>
      <FormField label={t("cronField.timeZone")}>
        <Select
          id={`${id}-zone`}
          value={timeZone}
          onValueChange={onTimeZoneChange}
        >
          {zones.map((zone) => (
            <option key={zone} value={zone}>
              {zone.replaceAll("_", " ")}
            </option>
          ))}
        </Select>
      </FormField>
      <div id={`${id}-preview`} className="cron-preview" aria-live="polite">
        <p>
          {presets.find((preset) => preset.value === normalized)?.description ??
            t("cronField.customCronSchedule")}
        </p>
        {preview.status === "error" ? (
          <InlineMessage role="alert">{preview.message}</InlineMessage>
        ) : preview.status === "valid" ? (
          <>
            <span className="field-help">{t("cronField.nextRuns")}</span>
            <ul>
              {preview.next.map((timestamp) => (
                <li key={timestamp}>
                  <time dateTime={new Date(timestamp * 1000).toISOString()}>
                    {format(timestamp)}
                  </time>
                </li>
              ))}
            </ul>
          </>
        ) : (
          <InlineMessage tone="info" role="status">
            {t("cronField.checkingSchedule")}
          </InlineMessage>
        )}
      </div>
    </Fieldset>
  );
}
