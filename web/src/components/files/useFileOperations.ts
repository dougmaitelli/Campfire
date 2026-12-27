import { useCallback, useEffect, useRef, useState } from "react";
import i18n from "../../i18n";

export function useFileOperations() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const alive = useRef(true);
  const pending = useRef(true);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const finishInitialLoad = useCallback(() => {
    pending.current = false;
  }, []);

  // The ref also rejects a second action before busy has rendered. Dialogs
  // use begin/finish directly so submission failures stay in the dialog.
  function begin() {
    if (pending.current) return false;
    pending.current = true;
    setBusy(true);
    return true;
  }

  function finish() {
    pending.current = false;
    if (alive.current) setBusy(false);
  }

  async function perform(work: () => void | Promise<void>) {
    if (!begin()) return;
    setError(null);
    try {
      await work();
    } catch (cause) {
      if (alive.current)
        setError(
          cause instanceof Error
            ? cause.message
            : i18n.t("serverFileBrowser.fileOperationFailed"),
        );
    } finally {
      finish();
    }
  }

  return {
    alive,
    busy,
    error,
    setError,
    finishInitialLoad,
    begin,
    finish,
    perform,
  };
}

export type FileOperations = ReturnType<typeof useFileOperations>;
