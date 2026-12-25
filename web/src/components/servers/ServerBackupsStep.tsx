import { ExistingBackupSchedules } from "./BackupScheduleFields";
import type { useServerWizardSave } from "../../hooks/useServerWizardSave";
import { BackupMode, BackupStorage } from "../../contracts/domains";
import { BackupRetentionFields } from "./BackupRetentionFields";
import { useTranslation } from "react-i18next";
import { Fieldset } from "../forms/Fieldset";
import { FormField } from "../forms/FormField";
import { RecurringTimingFields } from "../schedules/ScheduleTimingFields";
import type { useScheduleTiming } from "../../hooks/useScheduleTiming";
import { CheckboxField } from "../forms/CheckboxField";
import { ToggleSwitch } from "../forms/ToggleSwitch";
import { InlineMessage } from "../status/InlineMessage";
import { canPerformServer } from "../../permissions";
import type { Server } from "../../api/servers";
import { ContentState } from "../layout/ContentState";
import { type BackupPolicy } from "../../api/backups";

interface Props {
  backupPolicy: BackupPolicy | null;
  policyError: string | null;
  onChange: (policy: BackupPolicy) => void;
  s3Available: boolean;
  savedataAvailable: boolean;
  server: Server | null;
  createdID: string | undefined;
  scheduleStatus: ReturnType<typeof useServerWizardSave>["scheduleStatus"];
  createSchedule: boolean;
  onScheduleChange: (create: boolean) => void;
  backupTiming: ReturnType<typeof useScheduleTiming>;
  busy: boolean;
}

export function ServerBackupsStep({
  backupPolicy,
  policyError,
  onChange,
  s3Available,
  savedataAvailable,
  server,
  createdID,
  scheduleStatus,
  createSchedule,
  onScheduleChange,
  backupTiming,
  busy,
}: Props) {
  const { t } = useTranslation();
  return policyError ? (
    <InlineMessage role="alert">{policyError}</InlineMessage>
  ) : backupPolicy ? (
    <div className="form-stack page-inset">
      <FormField label={t("serverDrawer.backgroundS3Sync")}>
        <ToggleSwitch
          id="backup-storage"
          aria-label={t("serverDrawer.backgroundS3Sync")}
          checked={backupPolicy.storage === BackupStorage.S3}
          disabled={!s3Available && backupPolicy.storage !== BackupStorage.S3}
          onChange={(event) =>
            onChange({
              ...backupPolicy,
              storage: event.target.checked
                ? BackupStorage.S3
                : BackupStorage.Local,
            })
          }
        />
      </FormField>
      {!s3Available && (
        <p className="field-help">
          {t("serverDrawer.configureS3OnCampfireBeforeEnablingSync")}
        </p>
      )}
      {scheduleStatus === "conflict" && createdID ? (
        <ExistingBackupSchedules serverID={createdID} />
      ) : !server ? (
        <Fieldset
          className="form-stack form-stack-compact"
          disabled={scheduleStatus === "saved"}
        >
          <legend>{t("backupAutomation.title")}</legend>
          <CheckboxField
            checked={createSchedule}
            onChange={(event) => onScheduleChange(event.target.checked)}
          >
            {t("backupAutomation.create")}
          </CheckboxField>
          {createSchedule && (
            <>
              <p className="field-help">{t("backupAutomation.description")}</p>
              <RecurringTimingFields
                timing={backupTiming}
                disabled={busy || scheduleStatus === "saved"}
              />
            </>
          )}
        </Fieldset>
      ) : (
        canPerformServer(server, "readSchedules") && (
          <ExistingBackupSchedules serverID={server.id} />
        )
      )}
      <BackupRetentionFields
        mode={BackupMode.Full}
        s3Enabled={backupPolicy.storage === BackupStorage.S3}
        value={backupPolicy}
        onChange={(limits) => onChange({ ...backupPolicy, ...limits })}
      />
      {savedataAvailable && (
        <BackupRetentionFields
          mode={BackupMode.Savedata}
          s3Enabled={backupPolicy.storage === BackupStorage.S3}
          value={
            backupPolicy.savedata ?? {
              local_keep_last: 0,
              local_max_age_days: 0,
              remote_keep_last: 0,
              remote_max_age_days: 0,
            }
          }
          onChange={(limits) =>
            onChange({
              ...backupPolicy,
              savedata: limits,
            })
          }
        />
      )}
      <p className="field-help">
        {t(
          "serverDrawer.zeroDisablesALimitLocalAndS3CopiesExpireIndependently",
        )}
      </p>
    </div>
  ) : (
    <ContentState
      loading
      compact
      loadingLabel={t("serverDrawer.loadingBackupPolicy")}
    />
  );
}
