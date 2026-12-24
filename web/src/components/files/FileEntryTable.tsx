import type { ReactNode, RefObject } from "react";
import { useTranslation } from "react-i18next";
import { canOpenFile, fileExtension, type FileEntry } from "../../api/files";
import { FileKind } from "../../contracts/domains";
import { formattingLocale } from "../../i18n";
import { formatBytes } from "../../utils/formatBytes";
import { EMPTY_VALUE } from "../../utils/formatDisplayValue";
import { NavigationIcon } from "../navigation/NavigationIcon";
import { MarqueeSelection } from "../table/MarqueeSelection";
import { Table, TableRow } from "../table/Table";
import { TableSelectionCheckbox } from "../table/TableSelectionCheckbox";
import type { useTableDragDrop } from "../table/useTableDragDrop";
import type { TableSelection } from "../table/useTableSelection";
import { isExtractableArchive } from "./archiveFormats";

export function canActivateEntry(entry: FileEntry) {
  return (
    (entry.kind === FileKind.File && isExtractableArchive(entry.name)) ||
    canOpenFile(entry)
  );
}

export function FileEntryTable({
  entries,
  directory,
  rowsRef,
  revealedName,
  loading,
  busy,
  error,
  selectable,
  selection,
  drag,
  onOpen,
  onRetry,
  renderActions,
}: {
  entries: FileEntry[];
  directory: string;
  rowsRef: RefObject<HTMLTableSectionElement | null>;
  revealedName: string | undefined;
  loading: boolean;
  busy: boolean;
  error: string | undefined;
  selectable: boolean;
  selection: TableSelection;
  drag: ReturnType<typeof useTableDragDrop>;
  onOpen: (entry: FileEntry) => void;
  onRetry: () => void;
  renderActions: (entry: FileEntry) => ReactNode;
}) {
  const { t } = useTranslation();
  return (
    <MarqueeSelection selection={selection}>
      <Table
        className="file-list table-compact"
        aria-label={t("serverFileBrowser.files")}
        empty={loading || entries.length === 0}
        loading={loading}
        error={error}
        onRetry={onRetry}
        resource={t("serverFileBrowser.files2")}
        emptyMessage={t("serverFileBrowser.thisFolderIsEmpty")}
      >
        <thead>
          <tr>
            {selectable && (
              <th className="table-fit">
                <TableSelectionCheckbox selection={selection} />
              </th>
            )}
            <th className="file-icon-cell" />
            <th className="file-name-column">{t("common.name")}</th>
            <th className="table-fit table-mobile-hidden">
              {t("serverFileBrowser.fileType")}
            </th>
            <th className="table-fit">{t("common.size")}</th>
            <th className="table-fit table-date">
              {t("serverFileBrowser.modified")}
            </th>
            <th className="table-actions" aria-label={t("common.actions")} />
          </tr>
        </thead>
        <tbody ref={rowsRef}>
          {entries.map((entry) => (
            <TableRow
              key={entry.name}
              {...(selectable ? selection.rowProps(entry.name) : {})}
              {...(revealedName === entry.name
                ? {
                    ...(!selectable && { tabIndex: -1 }),
                    "data-search-match": true,
                  }
                : {})}
              {...drag.sourceProps(
                entry.name,
                selection.isSelected(entry.name) &&
                  entry.kind !== FileKind.Unsupported,
              )}
              {...(entry.kind === FileKind.Directory
                ? drag.targetProps(`${directory}${entry.name}/`)
                : {})}
              onOpen={
                busy || !canActivateEntry(entry)
                  ? undefined
                  : () => onOpen(entry)
              }
            >
              {selectable && (
                <td className="table-fit">
                  <TableSelectionCheckbox
                    selection={selection}
                    id={entry.name}
                  />
                </td>
              )}
              <td className="file-icon-cell">
                <span
                  className={`file-entry-icon${entry.kind === FileKind.Directory ? " file-entry-folder" : ""}`}
                >
                  <NavigationIcon
                    name={
                      entry.kind === FileKind.Directory
                        ? "folder"
                        : entry.kind === FileKind.File
                          ? "file"
                          : "link"
                    }
                  />
                </span>
              </td>
              <td className="file-name-column">
                <button
                  {...drag.sourceProps(
                    entry.name,
                    entry.kind !== FileKind.Unsupported,
                  )}
                  className="file-name"
                  disabled={busy || !canActivateEntry(entry)}
                  {...(selectable
                    ? selection.activationProps(entry.name)
                    : {
                        onClick: () => onOpen(entry),
                      })}
                >
                  <span className="file-entry-name">{entry.name}</span>
                  {entry.kind === FileKind.Unsupported && (
                    <span className="file-entry-meta">
                      {t("serverFileBrowser.symbolicLinkOrSpecialFile")}
                    </span>
                  )}
                </button>
              </td>
              <td className="table-fit file-entry-meta table-mobile-hidden">
                {entry.kind === FileKind.Directory
                  ? t("serverFileBrowser.folderType")
                  : entry.kind === FileKind.Unsupported
                    ? t("serverFileBrowser.specialType")
                    : fileExtension(entry.name).toUpperCase() ||
                      t("serverFileBrowser.fileTypeFallback")}
              </td>
              <td className="table-fit file-entry-meta">
                {entry.kind === FileKind.File
                  ? formatBytes(entry.size)
                  : entry.folder_bytes !== undefined
                    ? `${entry.size_partial ? "≥ " : ""}${formatBytes(entry.folder_bytes)}`
                    : EMPTY_VALUE}
              </td>
              <td className="table-fit file-entry-meta table-date">
                <time dateTime={entry.modified_at}>
                  {new Date(entry.modified_at).toLocaleString(
                    formattingLocale(),
                  )}
                </time>
              </td>
              <td className="table-actions">{renderActions(entry)}</td>
            </TableRow>
          ))}
        </tbody>
      </Table>
    </MarqueeSelection>
  );
}
