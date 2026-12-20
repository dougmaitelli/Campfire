import i18n from "../i18n";
import { ScheduleAction } from "../contracts/domains";
import { useTranslation } from "react-i18next";
import { FormField } from "../components/forms/FormField";
import { Button } from "../components/forms/Button";
import { InlineMessage } from "../components/status/InlineMessage";
import { TextInput } from "../components/forms/TextInput";
import { ToggleSwitch } from "../components/forms/ToggleSwitch";
import { Select } from "../components/forms/Select";
import { useRef, useState } from "react";
import type { Server } from "../api/servers";
import {
  deleteSchedule,
  isScheduleConflict,
  saveSchedule,
  type Schedule,
} from "../api/activity";
import { Drawer } from "../components/layout/Drawer";
import { DrawerDeleteButton } from "../components/layout/DrawerDeleteButton";
import { ScheduleTimingFields } from "../components/schedules/ScheduleTimingFields";
import { SchedulePluginFields } from "../components/schedules/SchedulePluginFields";
import { useSchedulePlugin } from "../hooks/useSchedulePlugin";
import type { AuthState } from "../contracts/auth";
import { oneOffHasPassed, useScheduleTiming } from "../hooks/useScheduleTiming";
import { CheckboxField } from "../components/forms/CheckboxField";
import { canManageSchedule } from "../permissions";
import { BackupMode } from "../api/backups";
import { BackupModeField } from "../components/servers/BackupModeField";
import { ResourceLimits } from "../config/policies";
import { useConfirmation } from "../hooks/useConfirmation";
import {
  formatScheduleName,
  scheduleActionLabel,
} from "../utils/formatScheduleName";

export function ScheduleDrawer({
  schedule,
  session,
  servers,
  onClose,
  onRefresh,
}: {
  schedule: Schedule | null;
  session: AuthState | null;
  servers: Server[];
  onClose: () => void;
  onRefresh: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const confirmation = useConfirmation();
  function allowedActions(id: string) {
    const selected = servers.find((item) => item.id === id);
    return [
      ScheduleAction.Backup,
      ScheduleAction.Restart,
      ScheduleAction.Start,
      ScheduleAction.Stop,
      ScheduleAction.Kill,
      ScheduleAction.Command,
      ScheduleAction.Plugin,
    ].filter(
      (item) =>
        (!schedule ||
          (item === ScheduleAction.Plugin) ===
            (schedule.action === ScheduleAction.Plugin)) &&
        canManageSchedule(selected, item, session),
    );
  }
  const [serverID, setServerID] = useState(
    schedule?.server_id ?? servers[0]?.id ?? "",
  );
  const [customName, setCustomName] = useState<string | null>(
    schedule?.name ?? null,
  );
  const actions = allowedActions(serverID);
  const [action, setAction] = useState<ScheduleAction | "">(
    schedule?.action ?? actions[0] ?? "",
  );
  const isPlugin = action === ScheduleAction.Plugin;
  const plugin = useSchedulePlugin(
    isPlugin && actions.includes(action) ? serverID : "",
    schedule,
  );
  const invalidAction =
    !action || !actions.includes(action) || (isPlugin && !plugin.target);
  const [command, setCommand] = useState("");
  const [backupMode, setBackupMode] = useState<BackupMode>(
    schedule?.backup_mode ?? BackupMode.Full,
  );
  const [backupStopServer, setBackupStopServer] = useState(
    schedule?.backup_stop_server ?? false,
  );
  const server = servers.find((item) => item.id === serverID);
  const savedataAvailable = server?.savedata_available === true;
  const invalidBackupMode =
    action === ScheduleAction.Backup &&
    backupMode === BackupMode.Savedata &&
    !savedataAvailable;
  const timing = useScheduleTiming(schedule);
  const { once, runAt, expression, timeZone } = timing;
  const name =
    customName ??
    formatScheduleName({
      serverName: server?.name ?? "",
      action,
      pluginActionName: plugin.action?.name,
      timing: once ? { once, runAt } : { once, expression, timeZone },
    });
  const [enabled, setEnabled] = useState(schedule?.enabled ?? true);
  const [onlyWhenRunning, setOnlyWhenRunning] = useState(
    schedule?.only_when_running ?? false,
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pending = useRef(false);
  const [deleting, setDeleting] = useState(false);
  const [conflict, setConflict] = useState(false);
  function failed(cause: unknown, fallback: string) {
    if (isScheduleConflict(cause)) {
      setConflict(true);
      void onRefresh();
      return;
    }
    setError(cause instanceof Error ? cause.message : fallback);
  }
  function changeServer(next: string) {
    if (next === serverID) return;
    setServerID(next);
    setCommand("");
    setBackupMode(BackupMode.Full);
    setBackupStopServer(false);
    setOnlyWhenRunning(false);
    plugin.selectPlugin("");
    const available = allowedActions(next);
    if (!action || !available.includes(action)) setAction(available[0] ?? "");
  }
  async function remove() {
    if (
      !schedule ||
      pending.current ||
      !(await confirmation.confirm({
        title: t("confirmDialog.deleteSchedule"),
        description: i18n.t(
          "scheduleDrawer.deleteScheduleHistoryWillBeRetained",
          {
            scheduleName: schedule.name,
          },
        ),
        confirmLabel: t("common.delete"),
        danger: true,
      }))
    )
      return;
    pending.current = true;
    setDeleting(true);
    setBusy(true);
    setError(null);
    try {
      await deleteSchedule(schedule);
      void onRefresh();
      onClose();
    } catch (cause) {
      failed(cause, t("scheduleDrawer.unableToDeleteSchedule"));
    } finally {
      pending.current = false;
      setDeleting(false);
      setBusy(false);
    }
  }
  async function submit() {
    if (pending.current || invalidBackupMode || !timing.valid || invalidAction)
      return;
    if (enabled && oneOffHasPassed(timing)) {
      setError(i18n.t("scheduleDrawer.chooseAFutureDateAndTimeForThisOneOff"));
      return;
    }
    pending.current = true;
    setBusy(true);
    setError(null);
    try {
      await saveSchedule(
        {
          server_id: serverID,
          name,
          action,
          ...(action === ScheduleAction.Backup
            ? { backup_mode: backupMode, backup_stop_server: backupStopServer }
            : {}),
          ...(isPlugin && plugin.target),
          command: action === ScheduleAction.Command ? command : "",
          ...timing.input,
          enabled,
          only_when_running: !isPlugin && onlyWhenRunning,
        },
        schedule,
      );
      void onRefresh();
      onClose();
    } catch (cause) {
      failed(cause, t("scheduleDrawer.unableToSaveSchedule"));
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <Drawer
      title={
        schedule
          ? t("scheduleDrawer.editSchedule")
          : t("scheduleDrawer.createSchedule")
      }
      description={t(
        "scheduleDrawer.oneOffAndRecurringOperationsRunWithYourCurrentPermissions",
      )}
      busy={busy}
      onClose={onClose}
      footerLeft={
        <Button disabled={busy} onClick={onClose}>
          {t("common.cancel")}
        </Button>
      }
      footerRight={
        <>
          <DrawerDeleteButton
            onDelete={
              schedule
                ? () => {
                    void remove();
                  }
                : undefined
            }
            disabled={busy || conflict}
            deleting={deleting}
          />
          <Button
            variant="primary"
            disabled={
              busy ||
              conflict ||
              invalidAction ||
              invalidBackupMode ||
              !name.trim() ||
              !serverID ||
              !timing.valid ||
              (action === ScheduleAction.Command &&
                !command.trim() &&
                schedule?.action !== ScheduleAction.Command)
            }
            onClick={() => {
              void submit();
            }}
            loading={busy && !deleting}
            loadingLabel={t("scheduleDrawer.saving")}
          >
            {t("scheduleDrawer.saveSchedule")}
          </Button>
        </>
      }
    >
      <div className="panel-content form-stack page-inset">
        {confirmation.dialog}
        {conflict && (
          <InlineMessage role="alert">
            {t("schedulesPage.changed")}
          </InlineMessage>
        )}
        {error && <InlineMessage role="alert">{error}</InlineMessage>}
        <FormField label={t("common.name")}>
          <TextInput
            id="schedule-name"
            maxLength={ResourceLimits.NameLength}
            value={name}
            onChange={(e) => setCustomName(e.target.value)}
          />
        </FormField>
        <FormField label={t("common.server")}>
          <Select
            id="schedule-server"
            value={serverID}
            disabled={busy || schedule !== null}
            onValueChange={changeServer}
          >
            {servers.map((server) => (
              <option key={server.id} value={server.id}>
                {server.name}
              </option>
            ))}
          </Select>
        </FormField>
        <FormField label={t("common.enabled")}>
          <ToggleSwitch
            aria-label={t("common.enabled")}
            checked={enabled}
            disabled={busy}
            onChange={(event) => setEnabled(event.target.checked)}
          />
        </FormField>
        <FormField label={t("scheduleDrawer.action")}>
          <Select
            id="schedule-action"
            value={action}
            disabled={busy || (isPlugin && !!schedule)}
            onValueChange={setAction}
          >
            {actions.map((value) => (
              <option key={value} value={value}>
                {scheduleActionLabel(value)}
              </option>
            ))}
          </Select>
        </FormField>
        {isPlugin && (
          <SchedulePluginFields
            selection={plugin}
            disabled={busy}
            onUseCron={once ? undefined : timing.setExpression}
          />
        )}
        {action === ScheduleAction.Backup && (
          <>
            <BackupModeField
              value={backupMode}
              onChange={setBackupMode}
              available={savedataAvailable}
              disabled={busy}
            />
            <CheckboxField
              checked={backupStopServer}
              disabled={busy}
              onChange={(event) => setBackupStopServer(event.target.checked)}
            >
              {t("scheduleDrawer.stopServerDuringBackup")}
            </CheckboxField>
            <p className="field-help">
              {t("scheduleDrawer.stopServerDuringBackupDescription")}
            </p>
          </>
        )}
        {action === ScheduleAction.Command && (
          <>
            <FormField
              label={t("scheduleDrawer.consoleCommand")}
              description={t(
                "scheduleDrawer.commandsAreStoredPrivatelyForExecutionWhenEditingACommand",
              )}
            >
              <TextInput
                id="schedule-command"
                type="password"
                autoComplete="off"
                value={command}
                maxLength={4096}
                onChange={(e) => setCommand(e.target.value)}
              />
            </FormField>
          </>
        )}
        {isPlugin && (
          <p className="field-help">{t("scheduleDrawer.pluginHelp")}</p>
        )}
        <ScheduleTimingFields timing={timing} disabled={busy} />
        {!isPlugin && (
          <>
            <CheckboxField
              checked={onlyWhenRunning}
              disabled={busy}
              onChange={(event) => setOnlyWhenRunning(event.target.checked)}
            >
              {t("scheduleDrawer.onlyRunWhenTheServerIsRunning")}
            </CheckboxField>
            <p className="field-help">
              {t(
                "scheduleDrawer.skipThisRunIfTheServerIsStoppedOtherwiseAttempt",
              )}
            </p>
            <p className="field-help">
              {t(
                "scheduleDrawer.workStaysPendingWhileItsSparkIsOfflineMissedRecurring",
              )}
            </p>
          </>
        )}
      </div>
    </Drawer>
  );
}
