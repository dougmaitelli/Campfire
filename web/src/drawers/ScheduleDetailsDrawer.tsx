import { formattingLocale } from "../i18n";
import { ScheduleAction, BackupMode } from "../contracts/domains";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Schedule } from "../api/activity";
import type { AuthState } from "../contracts/auth";
import type { Server } from "../api/servers";
import { ToggleSwitch } from "../components/forms/ToggleSwitch";
import { Checkbox } from "../components/forms/Checkbox";
import { DetailsList, DetailItem } from "../components/layout/DetailsList";
import { ResourceDetailsDrawer } from "./ResourceDetailsDrawer";
import { ResourceLink } from "../components/navigation/ResourceLink";
import { ScheduleNextRun } from "../components/schedules/ScheduleNextRun";
import { ScheduleExecutionHistory } from "../components/schedules/ScheduleExecutionHistory";
import { operationLabel } from "../components/servers/operationMessage";
import { useResourceLinks } from "../routing/useResourceLinks";
import { ScheduleDrawer } from "./ScheduleDrawer";
import { canPerformServer, canManageSchedule } from "../permissions";

export function ScheduleDetailsDrawer({
  schedule,
  session,
  servers,
  onClose,
  onRefresh,
}: {
  schedule: Schedule;
  session: AuthState | null;
  servers: Server[];
  onClose: () => void;
  onRefresh: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const links = useResourceLinks();
  // Polls update the list, not the version that owns the editor's draft.
  const [editing, setEditing] = useState<Schedule | null>(null);
  const server = servers.find((item) => item.id === schedule.server_id);
  const managed = servers.filter((item) =>
    canPerformServer(item, "manageSchedules"),
  );
  const canEdit = canManageSchedule(
    server,
    (editing ?? schedule).action,
    session,
  );
  const isPlugin = schedule.action === ScheduleAction.Plugin;
  if (editing && canEdit)
    return (
      <ScheduleDrawer
        schedule={editing}
        session={session}
        servers={managed}
        onClose={onClose}
        onRefresh={onRefresh}
      />
    );
  return (
    <ResourceDetailsDrawer
      title={schedule.name}
      description={t("scheduleDetailsDrawer.description")}
      onClose={onClose}
      onEdit={canEdit ? () => setEditing(schedule) : undefined}
      editLabel={t("scheduleDrawer.editSchedule")}
    >
      <DetailsList>
        <DetailItem label={t("common.name")}>{schedule.name}</DetailItem>
        <DetailItem label={t("common.server")}>
          <ResourceLink href={links.server(schedule.server_id)}>
            {server?.name ?? schedule.server_id}
          </ResourceLink>
        </DetailItem>
        <DetailItem label={t("common.enabled")}>
          <ToggleSwitch
            aria-label={t("common.enabled")}
            checked={schedule.enabled}
            disabled
          />
        </DetailItem>
        <DetailItem label={t("scheduleDrawer.action")}>
          {operationLabel(schedule.action)}
        </DetailItem>
        {isPlugin && (
          <>
            <DetailItem label={t("plugins.id")}>
              <code>{schedule.plugin_id}</code>
            </DetailItem>
            <DetailItem label={t("plugins.action")}>
              <code>{schedule.plugin_action}</code>
            </DetailItem>
            <DetailItem label={t("plugins.digest")}>
              <code>{schedule.plugin_digest}</code>
            </DetailItem>
            <DetailItem label={t("schedulesPage.runNow")}>
              {schedule.plugin_unavailable ? (
                t("common.unavailable")
              ) : (
                <Checkbox
                  aria-label={t("schedulesPage.runNow")}
                  checked={!!schedule.plugin_manual}
                  disabled
                />
              )}
            </DetailItem>
          </>
        )}
        {schedule.action === ScheduleAction.Backup && (
          <>
            <DetailItem label={t("backupModes.label")}>
              {t(
                schedule.backup_mode === BackupMode.Savedata
                  ? "backupModes.savedata"
                  : "backupModes.full",
              )}
            </DetailItem>
            <DetailItem label={t("scheduleDrawer.stopServerDuringBackup")}>
              <Checkbox
                aria-label={t("scheduleDrawer.stopServerDuringBackup")}
                checked={!!schedule.backup_stop_server}
                disabled
              />
            </DetailItem>
          </>
        )}
        <DetailItem label={t("scheduleDrawer.recurring")}>
          <Checkbox
            aria-label={t("scheduleDrawer.recurring")}
            checked={!!schedule.cron_expression}
            disabled
          />
        </DetailItem>
        {schedule.cron_expression && (
          <>
            <DetailItem label={t("scheduleDetailsDrawer.cronExpression")}>
              <code>{schedule.cron_expression}</code>
            </DetailItem>
            <DetailItem label={t("scheduleDetailsDrawer.timeZone")}>
              {schedule.time_zone}
            </DetailItem>
          </>
        )}
        {!schedule.cron_expression && schedule.next_run_at > 0 && (
          <DetailItem label={t("scheduleDrawer.runAt")}>
            <time
              dateTime={new Date(schedule.next_run_at * 1000).toISOString()}
            >
              {new Date(schedule.next_run_at * 1000).toLocaleString(
                formattingLocale(),
              )}
            </time>
          </DetailItem>
        )}
        <DetailItem label={t("schedulesPage.nextRun")}>
          <ScheduleNextRun
            at={schedule.next_run_at}
            enabled={schedule.enabled}
          />
        </DetailItem>
        <DetailItem label={t("schedulesPage.runsAs")}>
          <ResourceLink href={links.user(schedule.run_as_user_id)}>
            {schedule.username}
          </ResourceLink>
        </DetailItem>
        {!isPlugin && (
          <DetailItem label={t("scheduleDrawer.onlyRunWhenTheServerIsRunning")}>
            <Checkbox
              aria-label={t("scheduleDrawer.onlyRunWhenTheServerIsRunning")}
              checked={schedule.only_when_running}
              disabled
            />
          </DetailItem>
        )}
      </DetailsList>
      {isPlugin && (
        <p className="field-help">
          {t("scheduleDetailsDrawer.pluginActivity")}
        </p>
      )}
      {schedule.action === ScheduleAction.Command && (
        <p className="field-help">
          {t("scheduleDetailsDrawer.privateCommand")}
        </p>
      )}
      <ScheduleExecutionHistory key={schedule.id} scheduleID={schedule.id} />
    </ResourceDetailsDrawer>
  );
}
