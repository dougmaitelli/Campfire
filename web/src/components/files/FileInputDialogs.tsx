import { useTranslation } from "react-i18next";
import { manageFiles, type FileEntry } from "../../api/files";
import { FileOperation } from "../../contracts/domains";
import { InputDialog } from "../layout/InputDialog";
import { IndeterminateProgress } from "../status/IndeterminateProgress";
import { WorkProgress } from "../status/WorkProgress";
import { archiveFolderName } from "./archiveFormats";
import { entryName, join } from "./fileBrowserPaths";
import type { FileLocation } from "./useFileDirectory";
import type { BulkAction, FileTransfers } from "./useFileTransfers";

export function BulkActionDialog({
  bulkAction,
  selectedEntries,
  transfers: { archiveProgress, cancelArchive, bulkSubmit },
  onClose,
}: {
  bulkAction: BulkAction;
  selectedEntries: FileEntry[];
  transfers: FileTransfers;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const archiving = bulkAction.kind === "compress";
  const archiveFolder = archiving ? bulkAction.folder : undefined;
  return (
    <InputDialog
      title={t(
        archiving
          ? "serverFileBrowser.archiveSelected"
          : "serverFileBrowser.moveSelected",
      )}
      label={t(
        archiving
          ? "serverFileBrowser.archiveName"
          : "serverFileBrowser.destinationFolder",
      )}
      description={
        archiveFolder
          ? t("serverFileBrowser.archiveFolderDescription", {
              name: archiveFolder.name,
            })
          : t(
              archiving
                ? "serverFileBrowser.archiveDescription"
                : "serverFileBrowser.moveDescription",
              { count: selectedEntries.length },
            )
      }
      submitLabel={t(
        archiving
          ? "serverFileBrowser.archiveSelected"
          : "serverFileBrowser.move",
      )}
      initialValue={
        archiving
          ? `${archiveFolder?.name ?? "archive"}.tar.gz`
          : bulkAction.destination
      }
      onClose={onClose}
      onSubmit={(value) => bulkSubmit(bulkAction, selectedEntries, value)}
      busyContent={
        archiving &&
        (archiveProgress ? (
          <WorkProgress progress={archiveProgress} />
        ) : (
          <IndeterminateProgress label={t("fileCompression.preparing")} />
        ))
      }
      onCancelBusy={archiving ? cancelArchive : undefined}
    />
  );
}

export interface FileAction {
  kind: "rename" | "copy" | "extract";
  entry: FileEntry;
}

export function FileActionDialog({
  fileAction,
  location: { serverID, directory, refresh },
  transfers: { archiveProgress, cancelArchive, extract },
  onClose,
}: {
  fileAction: FileAction;
  location: FileLocation;
  transfers: FileTransfers;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  async function rename(entry: FileEntry, value: string) {
    const name = entryName(value);
    if (name === null || name === entry.name) return;
    await manageFiles(serverID, {
      operation: FileOperation.Rename,
      path: join(directory, entry.name),
      destination: join(directory, name),
    });
    await refresh("preserve");
  }

  if (fileAction.kind === "copy")
    return (
      <InputDialog
        key="copy"
        title={t("serverFileBrowser.copy")}
        label={t("serverFileBrowser.copyDestination")}
        description={t("serverFileBrowser.copyHelp", {
          name: fileAction.entry.name,
        })}
        submitLabel={t("serverFileBrowser.copy")}
        initialValue={join(
          directory,
          t("serverFileBrowser.copyName", { name: fileAction.entry.name }),
        )}
        onClose={onClose}
        onSubmit={async (value) => {
          await manageFiles(serverID, {
            operation: FileOperation.Copy,
            path: join(directory, fileAction.entry.name),
            destination: value.startsWith("/") ? value : join(directory, value),
          });
          await refresh("preserve");
        }}
      />
    );

  return (
    <InputDialog
      title={
        fileAction.kind === "rename"
          ? t("serverFileBrowser.rename2")
          : t("serverFileBrowser.extractArchive")
      }
      label={
        fileAction.kind === "rename"
          ? t("serverFileBrowser.newName")
          : t("fileExtraction.destinationFolder")
      }
      description={t(
        fileAction.kind === "extract"
          ? "fileExtraction.destinationHelp"
          : "serverFileBrowser.in",
        {
          fileActionEntryName: fileAction.entry.name,
          directoryTheRoot:
            directory === "/"
              ? t("serverFileBrowser.theRootFolder")
              : directory,
        },
      )}
      submitLabel={
        fileAction.kind === "rename"
          ? t("serverFileBrowser.rename2")
          : t("serverFileBrowser.extract")
      }
      initialValue={
        fileAction.kind === "rename"
          ? fileAction.entry.name
          : archiveFolderName(fileAction.entry.name)
      }
      busyContent={
        fileAction.kind !== "rename" &&
        (archiveProgress ? (
          <WorkProgress progress={archiveProgress} />
        ) : (
          <IndeterminateProgress
            label={t("serverFileBrowser.extracting", {
              name: fileAction.entry.name,
            })}
          />
        ))
      }
      onCancelBusy={fileAction.kind !== "rename" ? cancelArchive : undefined}
      onClose={onClose}
      onSubmit={(name) =>
        fileAction.kind === "rename"
          ? rename(fileAction.entry, name)
          : extract(fileAction.entry, name)
      }
    />
  );
}

export function CreateFileDialog({
  creating,
  location: { serverID, directory, refresh },
  createFile,
  onClose,
}: {
  creating: "file" | "folder";
  location: FileLocation;
  createFile: (path: string) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  async function create(value: string) {
    const name = entryName(value);
    if (name === null) return;
    if (creating === "folder") {
      await manageFiles(serverID, {
        operation: FileOperation.Mkdir,
        path: join(directory, name),
      });
      await refresh("clear");
    } else {
      createFile(join(directory, name));
    }
  }

  return (
    <InputDialog
      title={
        creating === "folder"
          ? t("serverFileBrowser.newFolder")
          : t("serverFileBrowser.newFile")
      }
      label={t("common.name")}
      description={t("serverFileBrowser.createIn", {
        directoryTheRoot:
          directory === "/" ? t("serverFileBrowser.theRootFolder") : directory,
      })}
      submitLabel={
        creating === "folder"
          ? t("serverFileBrowser.createFolder")
          : t("serverFileBrowser.createFile")
      }
      onClose={onClose}
      onSubmit={create}
    />
  );
}
