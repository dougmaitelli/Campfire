import { useState, useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import {
  snippets,
  saveSnippet,
  deleteSnippet,
  type Snippet,
} from "../../api/consoleLibrary";
import { EditableCombobox } from "../forms/EditableCombobox";
import { InputDialog } from "../layout/InputDialog";
import { ConfirmDialog } from "../layout/ConfirmDialog";

export function CommandSnippetInput({
  serverID,
  inputID,
  command,
  busy,
  onChange,
  onRecall,
  onError,
}: {
  serverID: string;
  inputID: string;
  command: string;
  busy: boolean;
  onChange: (value: string) => void;
  onRecall: (direction: number) => void;
  onError: (message: string) => void;
}) {
  const { t } = useTranslation();
  const [rows, setRows] = useState<Snippet[]>([]);
  const [saving, setSaving] = useState(false);
  const [removing, setRemoving] = useState<Snippet | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [selectedID, setSelectedID] = useState<number | null>(null);
  const revision = useRef(0);
  useEffect(
    () => () => {
      revision.current++;
    },
    [],
  );
  function refresh() {
    const request = ++revision.current;
    snippets(serverID)
      .then((items) => {
        if (request === revision.current) setRows(items);
      })
      .catch((e: Error) => {
        if (request === revision.current) onError(e.message);
      });
  }
  const menuAnchor = `--command-${inputID.replace(/[^a-zA-Z0-9_-]/g, "")}`;
  const match = rows.find((s) => s.id === selectedID && s.command === command);
  return (
    <>
      <div className="server-terminal-input" style={{ anchorName: menuAnchor }}>
        <span aria-hidden="true">{">"}</span>
        <EditableCombobox
          id={inputID}
          menuAnchor={menuAnchor}
          aria-label={t("serverTerminal.command")}
          placeholder={t(
            busy
              ? "serverTerminal.sending"
              : "serverTerminal.sendCommandPlaceholder",
          )}
          autoCapitalize="off"
          readOnly={busy}
          maxLength={4096}
          value={command}
          options={rows.map((s) => ({
            id: s.id,
            label: s.name,
            value: s.command,
            remove: {
              label: t("serverTerminal.deleteSnippet", { name: s.name }),
              run: () => {
                setError(null);
                setRemoving(s);
              },
            },
          }))}
          selectedID={match?.id ?? null}
          onOpen={refresh}
          menuLabel={t("serverTerminal.snippets")}
          emptyLabel={t("serverTerminal.emptySnippets")}
          onValueChange={(text, id) => {
            setSelectedID(id ?? null);
            onChange(text);
          }}
          onRecall={(direction) => {
            setSelectedID(null);
            onRecall(direction);
          }}
          footerActions={[
            ...(command.trim()
              ? [
                  {
                    label: t("serverTerminal.saveSnippet"),
                    run: () => setSaving(true),
                  },
                ]
              : []),
          ]}
        />
      </div>
      {saving && (
        <InputDialog
          title={t("serverTerminal.saveSnippet")}
          description={command}
          label={t("serverTerminal.snippetName")}
          submitLabel={t("serverTerminal.saveSnippet")}
          onClose={() => setSaving(false)}
          onSubmit={async (name) => {
            const row = await saveSnippet(serverID, name, command);
            setSelectedID(row.id);
            refresh();
          }}
        />
      )}
      {removing && (
        <ConfirmDialog
          title={t("serverTerminal.deleteSnippet", { name: removing.name })}
          description={removing.command}
          confirmLabel={t("common.delete")}
          danger
          error={error}
          busy={deleting}
          onClose={() => setRemoving(null)}
          onConfirm={() => {
            setDeleting(true);
            deleteSnippet(serverID, removing.id)
              .then(() => {
                setSelectedID(null);
                refresh();
                setRemoving(null);
              })
              .catch((e: Error) => setError(e.message))
              .finally(() => setDeleting(false));
          }}
        />
      )}
    </>
  );
}
