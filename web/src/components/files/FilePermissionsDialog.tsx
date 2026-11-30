import { useState } from "react";
import { useTranslation } from "react-i18next";
import { FileKind } from "../../contracts/domains";
import type { FileEntry } from "../../api/files";
import { InputDialog } from "../layout/InputDialog";
import { CheckboxField } from "../forms/CheckboxField";

export function FilePermissionsDialog({
  entries,
  onClose,
  onApply,
}: {
  entries: FileEntry[];
  onClose: () => void;
  onApply: (mode: number, recursive: boolean) => Promise<void>;
}) {
  const { t } = useTranslation();
  const [recursive, setRecursive] = useState(false);
  const hasFolders = entries.some((entry) => entry.kind === FileKind.Directory);
  const mode = entries[0]?.mode;
  return (
    <InputDialog
      title={t("serverFileBrowser.permissions")}
      label={t("serverFileBrowser.octalPermissions")}
      description={t(
        recursive && hasFolders
          ? "serverFileBrowser.recursivePermissionsHelp"
          : "serverFileBrowser.permissionsHelp",
        { count: entries.length },
      )}
      initialValue={
        mode !== undefined && entries.every((entry) => entry.mode === mode)
          ? mode.toString(8).padStart(3, "0")
          : ""
      }
      submitLabel={t("serverFileBrowser.savePermissions")}
      onClose={onClose}
      options={(busy) =>
        hasFolders && (
          <CheckboxField
            checked={recursive}
            disabled={busy}
            onChange={(e) => setRecursive(e.target.checked)}
          >
            {t("serverFileBrowser.includeFolderContents")}
          </CheckboxField>
        )
      }
      onSubmit={async (value) => {
        if (!/^[0-7]{3}$/.test(value))
          throw new Error(t("serverFileBrowser.invalidPermissions"));
        await onApply(Number.parseInt(value, 8), recursive && hasFolders);
      }}
    />
  );
}
