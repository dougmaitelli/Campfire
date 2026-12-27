import { useState } from "react";
import { useTranslation } from "react-i18next";
import { manageFiles, type FileEntry } from "../../api/files";
import { FileKind, FileOperation } from "../../contracts/domains";
import i18n from "../../i18n";
import { ConfirmDialog } from "../layout/ConfirmDialog";
import { ArchiveBrowser } from "./ArchiveBrowser";
import { join } from "./fileBrowserPaths";
import { FileChecksum } from "./FileChecksum";
import {
  BulkActionDialog,
  CreateFileDialog,
  FileActionDialog,
  type FileAction,
} from "./FileInputDialogs";
import { FilePermissionsDialog } from "./FilePermissionsDialog";
import type { FileLocation } from "./useFileDirectory";
import type { FileOperations } from "./useFileOperations";
import type { BulkAction, FileTransfers } from "./useFileTransfers";

export function useFileDialogs({
  location,
  operations: { begin, finish, busy },
  transfers,
  canDelete,
  createFile,
  selectedEntries,
}: {
  location: FileLocation;
  operations: FileOperations;
  transfers: FileTransfers;
  canDelete: boolean;
  createFile: (path: string) => void;
  selectedEntries: FileEntry[];
}) {
  const { t } = useTranslation();
  const { serverID, directory, refresh, setSelected } = location;
  const [creating, setCreating] = useState<"file" | "folder" | null>(null);
  const [fileAction, setFileAction] = useState<FileAction | null>(null);
  const [bulkAction, setBulkAction] = useState<BulkAction | null>(null);
  const [deleting, setDeleting] = useState<FileEntry[] | null>(null);
  const [checksumPath, setChecksumPath] = useState<string | null>(null);
  const [archivePath, setArchivePath] = useState<string | null>(null);
  const [permissionsEntries, setPermissionsEntries] = useState<
    FileEntry[] | null
  >(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const actionOpen =
    creating !== null ||
    fileAction !== null ||
    bulkAction !== null ||
    deleting !== null ||
    permissionsEntries !== null;

  function confirmDelete(items: FileEntry[]) {
    setDeleteError(null);
    setDeleting(items);
  }

  async function remove(items: FileEntry[]) {
    if (!canDelete || !begin()) return;
    setDeleteError(null);
    let remaining = items;
    try {
      for (const entry of items) {
        if (entry.kind === FileKind.Unsupported)
          throw new Error(t("serverFileBrowser.unableToDeleteThisEntry"));
        await manageFiles(serverID, {
          operation: FileOperation.Delete,
          expected_kind: entry.kind,
          path: join(directory, entry.name),
        });
        remaining = remaining.slice(1);
      }
      setDeleting(null);
    } catch (cause) {
      setDeleting(remaining);
      setDeleteError(
        cause instanceof Error
          ? cause.message
          : i18n.t("serverFileBrowser.unableToDeleteThisEntry"),
      );
    } finally {
      await refresh("preserve");
      finish();
    }
  }

  async function applyPermissions(
    entries: FileEntry[],
    mode: number,
    recursive: boolean,
  ) {
    for (const [index, entry] of entries.entries()) {
      try {
        await manageFiles(serverID, {
          operation: FileOperation.Chmod,
          path: join(directory, entry.name),
          mode,
          ...(recursive && entry.kind === FileKind.Directory
            ? { recursive: true }
            : {}),
        });
      } catch (cause) {
        const remaining = entries.slice(index);
        setPermissionsEntries(remaining);
        setSelected(remaining.map((item) => item.name));
        await refresh("preserve");
        throw new Error(
          t("serverFileBrowser.permissionsStopped", {
            confirmed: index,
            total: entries.length,
            name: entry.name,
            notStarted: remaining.length - 1,
            message:
              cause instanceof Error
                ? cause.message
                : t("inputDialog.unableToCompleteTheRequest"),
          }),
          { cause },
        );
      }
    }
    await refresh("clear");
  }

  return {
    blocksUpload: actionOpen || !!checksumPath || !!archivePath,
    blocksSelection:
      actionOpen || checksumPath !== null || archivePath !== null,
    setCreating,
    setFileAction,
    setBulkAction,
    setChecksumPath,
    setArchivePath,
    setPermissionsEntries,
    confirmDelete,
    dialogs: (
      <>
        {bulkAction && (
          <BulkActionDialog
            bulkAction={bulkAction}
            selectedEntries={selectedEntries}
            transfers={transfers}
            onClose={() => setBulkAction(null)}
          />
        )}
        {fileAction && (
          <FileActionDialog
            fileAction={fileAction}
            location={location}
            transfers={transfers}
            onClose={() => setFileAction(null)}
          />
        )}
        {checksumPath && (
          <FileChecksum
            key={`${serverID}:${checksumPath}`}
            serverID={serverID}
            path={checksumPath}
            onClose={() => setChecksumPath(null)}
          />
        )}
        {archivePath && (
          <ArchiveBrowser
            key={`${serverID}:${archivePath}`}
            serverID={serverID}
            path={archivePath}
            onClose={() => setArchivePath(null)}
          />
        )}
        {permissionsEntries && (
          <FilePermissionsDialog
            entries={permissionsEntries}
            onClose={() => setPermissionsEntries(null)}
            onApply={(mode, recursive) =>
              applyPermissions(permissionsEntries, mode, recursive)
            }
          />
        )}
        {deleting && (
          <ConfirmDialog
            title={
              deleting.length === 1
                ? t("serverFileBrowser.deleteOne", { name: deleting[0]!.name })
                : t("serverFileBrowser.deleteSelected")
            }
            description={
              deleting.length === 1
                ? t(
                    deleting[0]!.kind === FileKind.Directory
                      ? "serverFileBrowser.deleteFolderDescription"
                      : "serverFileBrowser.deleteFileDescription",
                  )
                : t("serverFileBrowser.deleteSelectedDescription", {
                    count: deleting.length,
                  })
            }
            confirmLabel={t("common.delete")}
            danger
            busy={busy}
            error={deleteError}
            onClose={() => setDeleting(null)}
            onConfirm={() => {
              void remove(deleting);
            }}
          />
        )}
        {creating && (
          <CreateFileDialog
            creating={creating}
            location={location}
            createFile={createFile}
            onClose={() => setCreating(null)}
          />
        )}
      </>
    ),
  };
}
