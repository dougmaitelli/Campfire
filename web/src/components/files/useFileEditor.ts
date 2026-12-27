import { useCallback, useState, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import {
  decodeBytes,
  encodeBytes,
  manageFiles,
  requestFileWrite,
} from "../../api/files";
import { FileOperation } from "../../contracts/domains";
import { useConfirmation } from "../../hooks/useConfirmation";
import { useNavigationGuard } from "../../hooks/useNavigationGuard";
import i18n from "../../i18n";

interface Editor {
  path: string;
  text: string;
  initial: string;
  revision: string | null;
}

export function useFileEditor(
  serverID: string,
  busy: boolean,
  alive: RefObject<boolean>,
) {
  const { t } = useTranslation();
  const [editor, setEditor] = useState<Editor | null>(null);
  const dirty = editor !== null && editor.text !== editor.initial;
  const { confirm, dialog: confirmationDialog } = useConfirmation();
  const confirmDiscard = useCallback(
    () =>
      confirm({
        title: t("serverFileBrowser.discardUnsavedFileChanges"),
        description: t("confirmDialog.discardFileDescription"),
        confirmLabel: t("confirmDialog.discard"),
        warning: true,
      }),
    [confirm, t],
  );
  useNavigationGuard(true, busy, dirty, confirmDiscard);

  const openFile = useCallback(
    async (path: string, signal?: AbortSignal) => {
      const result = await manageFiles(
        serverID,
        { operation: FileOperation.Read, path },
        signal,
      );
      let text: string;
      try {
        text = new TextDecoder("utf-8", { fatal: true }).decode(
          decodeBytes(result.data ?? ""),
        );
        if (text.includes("\u0000")) throw new Error("binary");
      } catch {
        throw new Error(
          i18n.t(
            "serverFileBrowser.thisFileIsBinaryUseDownloadInsteadOfEditing",
          ),
        );
      }
      if (!result.revision)
        throw new Error(i18n.t("serverFileBrowser.fileRevisionIsMissing"));
      if (!signal?.aborted && alive.current)
        setEditor({
          path: result.path,
          text,
          initial: text,
          revision: result.revision,
        });
    },
    [serverID, alive],
  );

  function createFile(path: string) {
    setEditor({ path, text: "", initial: "", revision: null });
  }

  function editText(text: string) {
    if (editor) setEditor({ ...editor, text });
  }

  async function save() {
    if (!editor) return;
    const result = await requestFileWrite(
      serverID,
      {
        operation: FileOperation.Write,
        path: editor.path,
        data: encodeBytes(new TextEncoder().encode(editor.text)),
      },
      editor.revision,
    );
    if (!result.revision)
      throw new Error(i18n.t("serverFileBrowser.fileRevisionIsMissing"));
    setEditor({ ...editor, initial: editor.text, revision: result.revision });
  }

  async function closeEditor(onClose: () => void) {
    if (!editor || busy) return;
    if (dirty && !(await confirmDiscard())) return;
    setEditor(null);
    onClose();
  }

  return {
    editor,
    dirty,
    openFile,
    createFile,
    editText,
    save,
    closeEditor,
    confirmationDialog,
  };
}
