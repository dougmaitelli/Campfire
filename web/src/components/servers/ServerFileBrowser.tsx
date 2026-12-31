import { useTranslation } from "react-i18next";
import {
  FILE_LIMIT,
  FILE_TRANSFER_LIMIT,
  type FileEntry,
} from "../../api/files";
import type { Server } from "../../api/servers";
import { FileKind } from "../../contracts/domains";
import i18n from "../../i18n";
import { canPerformServer } from "../../permissions";
import { isExtractableArchive } from "../files/archiveFormats";
import { PrerequisiteNote } from "../status/PrerequisiteNote";
import { FileSelectionBar } from "../files/FileSelectionBar";
import {
  FileBrowserToolbar,
  FileSFTPAccess,
} from "../files/FileBrowserToolbar";
import { Button } from "../forms/Button";
import { FormField } from "../forms/FormField";
import { Textarea } from "../forms/Textarea";
import { Panel } from "../layout/Panel";
import { InlineMessage } from "../status/InlineMessage";
import { OperationBanner } from "../status/OperationBanner";
import { canActivateEntry, FileEntryTable } from "../files/FileEntryTable";
import { useTableSelection } from "../table/useTableSelection";
import { useTableDragDrop } from "../table/useTableDragDrop";
import { canMoveItems } from "../files/moveFiles";
import { join } from "../files/fileBrowserPaths";
import "./files.css";
import { useFileEditor } from "../files/useFileEditor";
import { FileDropZone } from "../files/FileDropZone";
import { FileBreadcrumbs } from "../files/FileBreadcrumbs";
import { FileRowActions } from "../files/FileRowActions";
import { FileSearch } from "../files/FileSearch";
import { useFileOperations } from "../files/useFileOperations";
import { useFileDirectory } from "../files/useFileDirectory";
import { useFileTransfers } from "../files/useFileTransfers";
import { useFileDialogs } from "../files/useFileDialogs";

export function ServerFileBrowser({
  server,
  canWrite: runtimeCanWrite,
  initialFile,
}: {
  server: Server;
  canWrite: boolean;
  initialFile?: string | undefined;
}) {
  const { t } = useTranslation();
  const hasWritePermission = canPerformServer(server, "writeFiles");
  const hasDeletePermission =
    hasWritePermission && canPerformServer(server, "deleteFiles");
  const canWrite = runtimeCanWrite && hasWritePermission;
  const canDelete = canWrite && hasDeletePermission;
  const hasCopyPermission =
    hasWritePermission && canPerformServer(server, "readFiles");
  const operations = useFileOperations();
  const { busy, error, setError, perform } = operations;
  const fileEditor = useFileEditor(server.id, busy, operations.alive);
  const {
    editor,
    dirty,
    openFile,
    createFile,
    editText,
    save,
    closeEditor,
    confirmationDialog,
  } = fileEditor;
  const listing = useFileDirectory(
    server.id,
    hasWritePermission,
    initialFile,
    fileEditor,
    operations,
  );
  const { location, entries, selectable, selectedEntries, loadError } = listing;
  const { directory, refresh, setSelected } = location;
  const transfers = useFileTransfers(location, operations, canWrite);
  const actions = useFileDialogs({
    location,
    operations,
    transfers,
    canDelete,
    createFile,
    selectedEntries,
  });

  const scope = `${server.id}:${directory}`;
  const { loading, maxUploadBytes } = listing;
  const unavailable = busy || loading;
  const browsing = !unavailable && !editor;
  const canUpload =
    browsing && canWrite && maxUploadBytes !== null && !actions.blocksUpload;
  function uploadFiles(files: File[]) {
    if (canUpload) transfers.uploadFiles(files, maxUploadBytes);
  }

  const selection = useTableSelection({
    ids: selectable.map((entry) => entry.name),
    selectedIDs: listing.selected,
    onSelectionChange: setSelected,
    scope,
    disabled: !hasWritePermission || !browsing || actions.blocksSelection,
    onActivate: (name) => {
      const entry = entries.find((item) => item.name === name);
      if (entry && canActivateEntry(entry)) void perform(() => open(entry));
    },
  });
  const drag = useTableDragDrop({
    scope,
    disabled: selection.disabled || !canWrite,
    getItems: (name) =>
      selection.isSelected(name) ? selection.selectedIDs : [name],
    onDragItems: setSelected,
    canDrop: (names, destination) =>
      names.every((name) => selectable.some((entry) => entry.name === name)) &&
      canMoveItems(directory, names, destination),
    onDrop: (names, destination) => {
      setSelected([...names]);
      actions.setBulkAction({ kind: "move", destination });
    },
  });

  async function open(entry: FileEntry) {
    if (entry.kind === FileKind.Directory) {
      await listing.load(join(directory, entry.name));
      return;
    }
    if (entry.kind === FileKind.File && isExtractableArchive(entry.name)) {
      actions.setArchivePath(join(directory, entry.name));
      return;
    }
    if (entry.size > FILE_LIMIT)
      throw new Error(
        i18n.t("serverFileBrowser.textEditingIsLimitedTo1MiBDownloadThisFile"),
      );
    await openFile(join(directory, entry.name));
  }

  function download(entry: FileEntry) {
    if (entry.size > FILE_TRANSFER_LIMIT)
      throw new Error(i18n.t("serverFileBrowser.downloadsAreLimitedTo100GiB"));
    const anchor = document.createElement("a");
    anchor.href = `/api/v1/servers/${encodeURIComponent(server.id)}/files/download?${new URLSearchParams({ path: join(directory, entry.name) })}`;
    anchor.download = entry.name;
    anchor.click();
  }

  return (
    <Panel
      className="server-file-browser"
      title={t("serverFileBrowser.files")}
      leading={
        <>
          {!editor && <FileSFTPAccess serverID={server.id} />}
          {transfers.status}
          {error && (
            <OperationBanner onDismiss={() => setError(null)}>
              {error}
            </OperationBanner>
          )}
        </>
      }
      headingActions={
        !editor &&
        hasWritePermission && (
          <FileBrowserToolbar
            disabled={unavailable || !canWrite}
            hasUploadLimit={maxUploadBytes !== null}
            onCreate={actions.setCreating}
            onUpload={uploadFiles}
          />
        )
      }
      footerLeft={
        editor ? (
          <Button
            disabled={busy}
            onClick={() => {
              void closeEditor(() => void perform(() => refresh("clear")));
            }}
          >
            {t("serverFileBrowser.backToFiles")}
          </Button>
        ) : null
      }
      footerRight={
        editor && hasWritePermission ? (
          <Button
            variant="primary"
            disabled={busy || !canWrite}
            onClick={() => {
              void perform(save);
            }}
            loading={busy}
            loadingLabel={t("serverFileBrowser.saving")}
          >
            {t("serverFileBrowser.saveFile")}
          </Button>
        ) : null
      }
    >
      {confirmationDialog}
      {transfers.fileConflictDialog}
      <FileDropZone
        className="panel-content"
        enabled={canUpload}
        directory={directory}
        onFiles={uploadFiles}
        onError={setError}
      >
        {actions.dialogs}
        {loadError && (entries.length > 0 || editor !== null) && (
          <InlineMessage role="alert">
            {loadError.message}
            <Button disabled={busy} onClick={listing.retryListing}>
              {t("common.tryAgain")}
            </Button>
          </InlineMessage>
        )}
        {!canWrite && (
          <PrerequisiteNote>
            {t(
              hasWritePermission
                ? "serverFileBrowser.fileModificationsAreCurrentlyUnavailableWaitForTheCurrentOperation"
                : "serverFileBrowser.readOnlyAccess",
            )}
          </PrerequisiteNote>
        )}
        {editor ? (
          <div className="form-stack page-inset">
            <FormField label={<>{editor.path}</>}>
              <Textarea
                id="server-file-content"
                className="file-editor"
                value={editor.text}
                readOnly={!canWrite}
                disabled={busy}
                spellCheck={false}
                onChange={(event) => editText(event.target.value)}
              />
            </FormField>
            {dirty && (
              <p className="list-summary" role="status">
                {t("serverFileBrowser.unsavedChanges")}
              </p>
            )}
          </div>
        ) : (
          <>
            <div className="file-navigation-bar page-inset">
              <FileBreadcrumbs
                directory={directory}
                rootLabel={t("serverFileBrowser.root")}
                label={t("serverFileBrowser.fileDirectory")}
                disabled={busy}
                targetProps={drag.targetProps}
                onNavigate={(path) => void perform(() => listing.load(path))}
              />
              <FileSearch
                key={scope}
                serverID={server.id}
                directory={directory}
                disabled={unavailable}
                onReveal={listing.reveal}
              />
            </div>
            {drag.draggedIDs.length > 0 && (
              <p role="status" className="file-drag-status page-inset">
                {t("serverFileBrowser.draggingItems", {
                  count: drag.draggedIDs.length,
                })}
              </p>
            )}
            {listing.staleSizes && (
              <InlineMessage tone="info">{t("fileUsage.stale")}</InlineMessage>
            )}
            {listing.partialFolder && (
              <InlineMessage tone="info">
                {t("fileSearch.partialFolder")}
              </InlineMessage>
            )}
            <FileEntryTable
              entries={entries}
              directory={directory}
              rowsRef={listing.fileRows}
              revealedName={listing.revealedName}
              loading={loading}
              busy={busy}
              error={loadError?.message}
              selectable={hasWritePermission}
              selection={selection}
              drag={drag}
              onOpen={(entry) => void perform(() => open(entry))}
              onRetry={listing.retryListing}
              renderActions={(entry) => (
                <FileRowActions
                  entry={entry}
                  busy={busy}
                  writable={canWrite}
                  onDownload={() => void perform(() => download(entry))}
                  onChecksum={() =>
                    actions.setChecksumPath(join(directory, entry.name))
                  }
                  onArchive={
                    hasWritePermission
                      ? () =>
                          actions.setBulkAction({
                            kind: "compress",
                            folder: entry,
                          })
                      : undefined
                  }
                  onExtract={
                    hasWritePermission
                      ? () => actions.setFileAction({ kind: "extract", entry })
                      : undefined
                  }
                  onCopy={
                    hasCopyPermission
                      ? () => actions.setFileAction({ kind: "copy", entry })
                      : undefined
                  }
                  onRename={
                    hasWritePermission
                      ? () => actions.setFileAction({ kind: "rename", entry })
                      : undefined
                  }
                  onDelete={
                    hasDeletePermission
                      ? () => actions.confirmDelete([entry])
                      : undefined
                  }
                />
              )}
            />
            {hasWritePermission && (
              <FileSelectionBar
                count={selectedEntries.length}
                canClear={!selection.disabled}
                writable={!busy && canWrite}
                onClear={selection.clear}
                onPermissions={() =>
                  actions.setPermissionsEntries(selectedEntries)
                }
                onMove={() =>
                  actions.setBulkAction({
                    kind: "move",
                    destination: directory,
                  })
                }
                onArchive={() => actions.setBulkAction({ kind: "compress" })}
                onDelete={
                  hasDeletePermission
                    ? () => actions.confirmDelete(selectedEntries)
                    : undefined
                }
              />
            )}
          </>
        )}
      </FileDropZone>
    </Panel>
  );
}
