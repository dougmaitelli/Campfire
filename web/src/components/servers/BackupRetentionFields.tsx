import { BackupRetentionLimits } from "../../config/policies";
import { BackupMode } from "../../contracts/domains";
import { useTranslation } from "react-i18next";
import type { BackupRetention, RetentionPreset } from "../../api/backups";
import { Fieldset } from "../forms/Fieldset";
import { FormField } from "../forms/FormField";
import { Select } from "../forms/Select";
import { TextInput } from "../forms/TextInput";
import "./backup-retention.css";

export function BackupRetentionFields({
  mode,
  s3Enabled,
  value,
  onChange,
}: {
  mode: BackupMode;
  s3Enabled: boolean;
  value: BackupRetention;
  onChange: (value: BackupRetention) => void;
}) {
  const { t } = useTranslation();
  const locations: ("local" | "remote")[] = s3Enabled
    ? ["local", "remote"]
    : ["local"];
  return (
    <Fieldset className="form-stack form-stack-compact">
      <legend>
        {t(
          mode === BackupMode.Full
            ? "backupModes.full"
            : "backupModes.savedata",
        )}
      </legend>
      {locations.map((location) => {
        const local = location === "local";
        const key = `${location}_preset` as const;
        const preset = value[key] ?? "";
        return (
          <div key={location} className="form-stack form-stack-compact">
            <FormField
              label={t(
                local
                  ? "backupAutomation.localPolicy"
                  : "backupAutomation.remotePolicy",
              )}
            >
              <Select<RetentionPreset>
                id={`backup-${mode}-${key}`}
                value={preset}
                onValueChange={(next) => onChange({ ...value, [key]: next })}
              >
                <option value="">{t("backupAutomation.customLimits")}</option>
                <option value="daily_3">
                  {t("backupAutomation.threeDailyPolicy")}
                </option>
                <option value="daily_7">
                  {t("backupAutomation.sevenDailyPolicy")}
                </option>
                <option value="weekly">
                  {t("backupAutomation.weeklyPolicy")}
                </option>
                <option value="monthly">
                  {t("backupAutomation.monthlyPolicy")}
                </option>
              </Select>
            </FormField>
            {!preset && (
              <div className="backup-retention-grid">
                {(
                  [
                    [
                      `${location}_keep_last`,
                      local
                        ? "serverDrawer.localCopiesToKeep"
                        : "serverDrawer.s3CopiesToKeep",
                      BackupRetentionLimits.Copies,
                    ],
                    [
                      `${location}_max_age_days`,
                      local
                        ? "serverDrawer.localMaximumAgeDays"
                        : "serverDrawer.s3MaximumAgeDays",
                      BackupRetentionLimits.AgeDays,
                    ],
                  ] as const
                ).map(([field, label, max]) => (
                  <FormField key={field} label={t(label)}>
                    <TextInput
                      id={`backup-${mode}-${field}`}
                      type="number"
                      min={0}
                      max={max}
                      step={1}
                      required
                      value={value[field]}
                      onChange={(event) =>
                        onChange({
                          ...value,
                          [field]: Number(event.target.value),
                        })
                      }
                    />
                  </FormField>
                ))}
              </div>
            )}
          </div>
        );
      })}
    </Fieldset>
  );
}
