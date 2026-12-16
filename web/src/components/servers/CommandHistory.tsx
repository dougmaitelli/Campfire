import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { commandHistory, type HistoryItem } from "../../api/consoleLibrary";
import { Drawer } from "../layout/Drawer";
import { Table, TableRow } from "../table/Table";
import { TextInput } from "../forms/TextInput";

export function CommandHistory({
  serverID,
  onClose,
  onUse,
}: {
  serverID: string;
  onClose: () => void;
  onUse?: ((command: string) => void) | undefined;
}) {
  const { t, i18n } = useTranslation();
  const [rows, setRows] = useState<HistoryItem[] | null>(null);
  const [query, setQuery] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    let active = true;
    commandHistory(serverID)
      .then((items) => {
        if (active) setRows(items);
      })
      .catch((e: Error) => {
        if (active) setError(e.message);
      });
    return () => {
      active = false;
    };
  }, [serverID]);
  const visible = (rows ?? []).filter((row) =>
    `${row.command} ${row.username}`
      .toLowerCase()
      .includes(query.trim().toLowerCase()),
  );
  return (
    <Drawer
      busy={false}
      title={t("serverTerminal.history")}
      onClose={onClose}
      footerLeft={null}
      footerRight={null}
    >
      <div className="panel-content form-stack">
        <TextInput
          className="page-inset"
          type="search"
          aria-label={t("serverTerminal.historySearch")}
          placeholder={t("serverTerminal.historySearch")}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <Table
          empty={!visible.length}
          loading={rows === null && !error}
          error={error}
          resource={t("serverTerminal.history")}
        >
          <thead>
            <tr>
              <th>{t("serverTerminal.command")}</th>
              <th>{t("serverTerminal.sentBy")}</th>
              <th>{t("serverTerminal.sentAt")}</th>
            </tr>
          </thead>
          <tbody>
            {visible.map((row) => (
              <TableRow
                key={row.id}
                onOpen={onUse ? () => onUse(row.command) : undefined}
                tabIndex={onUse ? 0 : undefined}
                onKeyDown={(event) => {
                  if (onUse && (event.key === "Enter" || event.key === " ")) {
                    event.preventDefault();
                    onUse(row.command);
                  }
                }}
              >
                <td>
                  <code>{row.command}</code>
                </td>
                <td>{row.username}</td>
                <td>
                  {new Date(row.created_at).toLocaleString(i18n.language)}
                </td>
              </TableRow>
            ))}
          </tbody>
        </Table>
      </div>
    </Drawer>
  );
}
