import { useTranslation } from "react-i18next";
import { ActionMenu, type ActionMenuItem } from "../forms/ActionMenu";
import { FileKind } from "../../contracts/domains";
import { FILE_TRANSFER_LIMIT, type FileEntry } from "../../api/files";
import { isExtractableArchive } from "./archiveFormats";

export function FileRowActions({
  entry,
  busy,
  writable,
  onDownload,
  onChecksum,
  onExtract,
  onArchive,
  onCopy,
  onRename,
  onDelete,
}: {
  entry: FileEntry;
  busy: boolean;
  writable: boolean;
  onDownload: () => void;
  onChecksum: () => void;
  onExtract: (() => void) | undefined;
  onArchive: (() => void) | undefined;
  onCopy: (() => void) | undefined;
  onRename: (() => void) | undefined;
  onDelete: (() => void) | undefined;
}) {
  const { t } = useTranslation();
  const items: ActionMenuItem[] = [];
  if (entry.kind === FileKind.File) {
    items.push(
      {
        label: t("serverFileBrowser.download"),
        icon: "download",
        disabled: entry.size > FILE_TRANSFER_LIMIT,
        onSelect: onDownload,
      },
      {
        label: t("fileChecksum.action"),
        icon: "checksum",
        disabled: entry.size > FILE_TRANSFER_LIMIT,
        onSelect: onChecksum,
      },
    );
    if (onExtract && isExtractableArchive(entry.name))
      items.push({
        label: t("serverFileBrowser.extract"),
        icon: "extract",
        disabled: !writable,
        onSelect: onExtract,
      });
  }
  if (entry.kind === FileKind.Directory && onArchive)
    items.push({
      label: t("serverFileBrowser.archiveSelected"),
      icon: "compress",
      disabled: !writable,
      onSelect: onArchive,
    });
  if (entry.kind !== FileKind.Unsupported && onCopy)
    items.push({
      label: t("serverFileBrowser.copy"),
      icon: "copy",
      disabled: !writable,
      onSelect: onCopy,
    });
  if (entry.kind !== FileKind.Unsupported && onRename)
    items.push({
      label: t("serverFileBrowser.rename2"),
      icon: "rename",
      disabled: !writable,
      onSelect: onRename,
    });
  if (entry.kind !== FileKind.Unsupported && onDelete)
    items.push({
      label: t("common.delete"),
      icon: "delete",
      tone: "danger",
      disabled: !writable,
      onSelect: onDelete,
    });
  return items.length ? (
    <ActionMenu
      size="small"
      label={t("serverFileBrowser.fileActions", { name: entry.name })}
      disabled={busy}
      items={items}
    />
  ) : null;
}
