import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { listSchedules, type Schedule } from "../../api/activity";
import { ScheduleAction } from "../../contracts/domains";
import { useResourceLinks } from "../../routing/useResourceLinks";
import { ResourceLink } from "../navigation/ResourceLink";
import { InlineMessage } from "../status/InlineMessage";
import { Fieldset } from "../forms/Fieldset";

export function ExistingBackupSchedules({ serverID }: { serverID: string }) {
  const { t } = useTranslation();
  const links = useResourceLinks();
  const [items, setItems] = useState<Schedule[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    void listSchedules(controller.signal, serverID)
      .then((rows) => {
        if (!controller.signal.aborted)
          setItems(
            rows.filter(
              (row) =>
                row.server_id === serverID &&
                row.action === ScheduleAction.Backup,
            ),
          );
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted)
          setError(
            cause instanceof Error
              ? cause.message
              : t("backupAutomation.loadFailed"),
          );
      });
    return () => controller.abort();
  }, [serverID, t]);
  return (
    <Fieldset>
      <legend>{t("backupAutomation.title")}</legend>
      {error ? (
        <InlineMessage role="alert">{error}</InlineMessage>
      ) : items === null ? (
        <p role="status">{t("backupAutomation.loading")}</p>
      ) : items.length === 0 ? (
        <p>{t("backupAutomation.none")}</p>
      ) : (
        <ul>
          {items.map((row) => (
            <li key={row.id}>
              <ResourceLink href={links.schedule(row.id)}>
                {row.name}
              </ResourceLink>
              {!row.enabled && ` (${t("backupAutomation.paused")})`}
            </li>
          ))}
        </ul>
      )}
    </Fieldset>
  );
}
