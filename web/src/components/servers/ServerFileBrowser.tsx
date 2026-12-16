import {
  FileKind,
  FileOperation,
  FileUploadPhase,
  BrowserPublicationStatus,
  ExtractionState,
} from "../../contracts/domains";
import { API_READ_TIMEOUT_MS } from "../../api/client";
import i18n, { formattingLocale } from "../../i18n";
import { useTranslation, Trans } from "react-i18next";
import { PrerequisiteNote } from "../status/PrerequisiteNote";
import { ActionGroup } from "../layout/ActionGroup";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { FormField } from "../forms/FormField";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";
import { OperationBanner } from "../status/OperationBanner";
import { compressArchive } from "../files/compressArchive";
import {
  archiveFolderName,
  isExtractableArchive,
} from "../files/archiveFormats";
import { IndeterminateProgress } from "../status/IndeterminateProgress";
import { Textarea } from "../forms/Textarea";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { Server } from "../../api/servers";
import {
  decodeBytes,
  canOpenFile,
  fileExtension,
  encodeBytes,
  fileLimit,
  fileTransferLimit,
  manageFiles,
  uploadLimit,
} from "../../api/files";
import type { FileEntry } from "../../api/files";
import { Panel } from "../layout/Panel";
import { InputDialog } from "../layout/InputDialog";
import { ConfirmDialog } from "../layout/ConfirmDialog";
import { NavigationIcon } from "../navigation/NavigationIcon";
import { Table, TableRow } from "../table/Table";
import { useTableSelection } from "../table/useTableSelection";
import { TableSelectionCheckbox } from "../table/TableSelectionCheckbox";
import { MarqueeSelection } from "../table/MarqueeSelection";
import { useTableDragDrop } from "../table/useTableDragDrop";
import { canMoveItems, moveFiles } from "../files/moveFiles";
import { formatBytes } from "../../utils/formatBytes";
import { EMPTY_VALUE } from "../../utils/formatDisplayValue";
import "./files.css";
import { Permission } from "../../api/permissions";
import { canPerformServer } from "../../permissions";
import { useNavigationGuard } from "../../hooks/useNavigationGuard";
import { useConfirmation } from "../../hooks/useConfirmation";
import { FileDropZone } from "../files/FileDropZone";
import { FileUploadProgress } from "../files/FileUploadProgress";
import type { UploadProgress } from "../files/uploadTypes";

import { FilePermissionsDialog } from "../files/FilePermissionsDialog";
import { sizedListing } from "../files/folderSizes";
import { useFolderSizes } from "../files/useFolderSizes";
import { FileBreadcrumbs } from "../files/FileBreadcrumbs";
import { FileRowActions } from "../files/FileRowActions";
import { FileChecksum } from "../files/FileChecksum";
import { ArchiveBrowser } from "../files/ArchiveBrowser";
import { FileSearch } from "../files/FileSearch";
import { FileResults } from "../files/FileResults";
import { WorkProgress } from "../status/WorkProgress";
import type { WorkProgress as Measurement } from "../../api/workProgress";
import { summarizeFileOutcomes, type FileOutcome } from "../files/fileOutcomes";
import { useFileConflicts } from "../files/useFileConflicts";
import { extractArchive } from "../files/extractArchive";
import { uploadFiles as runUploads } from "../files/uploadFiles";
import { normalizeFileName } from "../files/fileNames";

interface Editor {
  path: string;
  text: string;
  initial: string;
  revision: string;
}

function canActivateEntry(entry: FileEntry) {
  return (
    (entry.kind === FileKind.File && isExtractableArchive(entry.name)) ||
    canOpenFile(entry)
  );
}

function join(directory: string, name: string) {
  return `${directory}${name}`;
}

function entryName(value: string | null): string | null {
  if (value === null) return null;
  const name = normalizeFileName(value);
  if (name === null)
    throw new Error(
      i18n.t("serverFileBrowser.enterAFileOrFolderNameWithoutSlashesOrControl"),
    );
  return name;
}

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
  const fileActionLabels = {
    permissions: t("serverFileBrowser.permissions"),
    move: t("serverFileBrowser.move"),
    archive: t("serverFileBrowser.archiveSelected"),
    delete: t("common.delete"),
  };
  const hasWritePermission = canPerformServer(server, "writeFiles");
  const hasDeletePermission = canPerformServer(server, "deleteFiles");
  const canWrite = runtimeCanWrite && hasWritePermission;
  const canDelete = canWrite && hasDeletePermission;
  const [directory, setDirectory] = useState("/");
  const [listed, setEntries] = useState<FileEntry[]>([]);
  const [editor, setEditor] = useState<Editor | null>(null);
  const [partialFolder, setPartialFolder] = useState(false);
  const [revealed, setRevealed] = useState<{ name: string } | null>(null);
  const { sizes: activeSizes, stale: staleSizes } = useFolderSizes(
    server.id,
    directory,
    listed,
    editor === null,
  );
  const entries = useMemo(
    () => sizedListing(listed, activeSizes?.folders),
    [listed, activeSizes],
  );
  const fileRows = useRef<HTMLTableSectionElement>(null);
  useEffect(() => {
    if (revealed) {
      const row = fileRows.current?.querySelector<HTMLTableRowElement>(
        "tr[data-search-match]",
      );
      row?.focus({ preventScroll: true });
      row?.scrollIntoView({ block: "nearest" });
    }
  }, [revealed]);
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [maxUploadBytes, setMaxUploadBytes] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loadError, setLoadError] = useState<{
    path: string;
    reveal?: string | undefined;
    message: string;
  } | null>(null);
  const [creating, setCreating] = useState<"file" | "folder" | null>(null);
  const [fileAction, setFileAction] = useState<{
    kind: "rename" | "copy" | "extract";
    entry: FileEntry;
  } | null>(null);
  const [deleting, setDeleting] = useState<FileEntry[] | null>(null);
  const [checksumPath, setChecksumPath] = useState<string | null>(null);
  const [archivePath, setArchivePath] = useState<string | null>(null);
  const [permissionsEntries, setPermissionsEntries] = useState<
    FileEntry[] | null
  >(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [bulkAction, setBulkAction] = useState<
    | { kind: "compress"; folder?: FileEntry }
    | { kind: "move"; destination: string }
    | null
  >(null);
  const archiving = bulkAction?.kind === "compress";
  const archiveFolder = archiving ? bulkAction.folder : undefined;
  const selectable = entries.filter(
    (entry) => entry.kind !== FileKind.Unsupported,
  );
  const selectedNames = new Set(selected);
  const selectedEntries = selectable.filter((entry) =>
    selectedNames.has(entry.name),
  );
  const actionEntries = archiveFolder ? [archiveFolder] : selectedEntries;
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const pending = useRef(true);
  const alive = useRef(true);
  const transfer = useRef<AbortController | null>(null);
  const uploadInput = useRef<HTMLInputElement | null>(null);
  const [progress, setProgress] = useState<UploadProgress | null>(null);
  const [archiveProgress, setArchiveProgress] = useState<Measurement>();
  const [fileOperationNotice, setFileOperationNotice] = useState<{
    tone: "info" | "success" | "error";
    text: string | null;
    outcomes: FileOutcome[];
    operation?: "upload" | "extract";
  } | null>(null);
  const { createSession, dialog: fileConflictDialog } = useFileConflicts();
  const canUpload =
    canWrite &&
    !busy &&
    !loading &&
    maxUploadBytes !== null &&
    !editor &&
    !creating &&
    !fileAction &&
    !deleting &&
    !checksumPath &&
    !archivePath &&
    !permissionsEntries &&
    !bulkAction;
  const selection = useTableSelection({
    ids: selectable.map((entry) => entry.name),
    selectedIDs: selected,
    onSelectionChange: setSelected,
    scope: `${server.id}:${directory}`,
    disabled:
      !hasWritePermission ||
      busy ||
      loading ||
      editor !== null ||
      creating !== null ||
      fileAction !== null ||
      deleting !== null ||
      checksumPath !== null ||
      archivePath !== null ||
      permissionsEntries !== null ||
      bulkAction !== null,
    onActivate: (name) => {
      const entry = entries.find((item) => item.name === name);
      if (entry && canActivateEntry(entry)) void perform(() => open(entry));
    },
  });
  const drag = useTableDragDrop({
    scope: `${server.id}:${directory}`,
    disabled: selection.disabled || !canWrite,
    getItems: (name) =>
      selection.isSelected(name) ? selection.selectedIDs : [name],
    onDragItems: setSelected,
    canDrop: (names, destination) =>
      names.every((name) => selectable.some((entry) => entry.name === name)) &&
      canMoveItems(directory, names, destination),
    onDrop: (names, destination) => {
      setSelected([...names]);
      setBulkAction({ kind: "move", destination });
    },
  });
  useNavigationGuard(
    true,
    busy,
    editor !== null && editor.text !== editor.initial,
    confirmDiscard,
  );
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      transfer.current?.abort();
    };
  }, []);
  const openFile = useCallback(
    async (path: string, signal?: AbortSignal) => {
      const result = await manageFiles(
        server.id,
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
    [server.id],
  );
  const load = useCallback(
    (
      path: string,
      signal?: AbortSignal,
      preserveSelection = false,
      reveal?: string,
    ) =>
      manageFiles(
        server.id,
        {
          operation: FileOperation.List,
          path,
          browse: reveal ? { reveal } : {},
        },
        signal,
      )
        .then((result) => {
          if (!signal?.aborted && alive.current) {
            setEntries(result.entries ?? []);
            setPartialFolder(!!result.incomplete);
            setDirectory(result.path);
            setLoadError(null);
            const found =
              reveal &&
              result.entries?.some(
                (entry) =>
                  entry.name === reveal && entry.kind === FileKind.File,
              );
            setRevealed(found ? { name: reveal } : null);
            if (reveal && !found)
              setError(i18n.t("fileSearch.gone", { name: reveal }));
            setSelected((current) =>
              preserveSelection
                ? current.filter((name) =>
                    result.entries?.some((entry) => entry.name === name),
                  )
                : [],
            );
          }
        })
        .catch((cause: unknown) => {
          if (!signal?.aborted && alive.current)
            setLoadError({
              path,
              reveal,
              message:
                cause instanceof Error
                  ? cause.message
                  : i18n.t("serverFileBrowser.unableToLoadFiles"),
            });
        }),
    [server.id],
  );
  useEffect(() => {
    const controller = new AbortController();
    void Promise.all([
      load(
        initialFile
          ? `/${initialFile.slice(0, initialFile.lastIndexOf("/") + 1)}`
          : "/",
        controller.signal,
      ),
      initialFile
        ? openFile(initialFile, controller.signal)
        : Promise.resolve(),
      hasWritePermission
        ? uploadLimit(
            server.id,
            AbortSignal.any([
              controller.signal,
              AbortSignal.timeout(API_READ_TIMEOUT_MS),
            ]),
          ).then((limit) => {
            if (!controller.signal.aborted) setMaxUploadBytes(limit);
          })
        : Promise.resolve(),
    ])
      .catch((cause: unknown) => {
        if (!controller.signal.aborted)
          setError(
            cause instanceof Error
              ? cause.message
              : i18n.t("serverFileBrowser.unableToLoadFiles"),
          );
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          pending.current = false;
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [load, server.id, hasWritePermission, initialFile, openFile]);
  async function perform(work: () => void | Promise<void>) {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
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
      pending.current = false;
      if (alive.current) setBusy(false);
    }
  }
  async function open(entry: FileEntry) {
    if (entry.kind === FileKind.Directory) {
      await load(join(directory, entry.name));
      return;
    }
    if (entry.kind === FileKind.File && isExtractableArchive(entry.name)) {
      setArchivePath(join(directory, entry.name));
      return;
    }
    if (entry.size > fileLimit)
      throw new Error(
        i18n.t("serverFileBrowser.textEditingIsLimitedTo1MiBDownloadThisFile"),
      );
    await openFile(join(directory, entry.name));
  }
  function retryListing() {
    void perform(async () => {
      setLoading(true);
      try {
        await load(
          loadError?.path ?? directory,
          undefined,
          false,
          loadError?.reveal,
        );
      } finally {
        if (alive.current) setLoading(false);
      }
    });
  }
  function download(entry: FileEntry) {
    if (entry.size > fileTransferLimit)
      throw new Error(i18n.t("serverFileBrowser.downloadsAreLimitedTo100GiB"));
    const anchor = document.createElement("a");
    anchor.href = `/api/v1/servers/${encodeURIComponent(server.id)}/files/download?${new URLSearchParams({ path: join(directory, entry.name) })}`;
    anchor.download = entry.name;
    anchor.click();
  }
  async function save() {
    if (!editor) return;
    const result = await manageFiles(server.id, {
      operation: FileOperation.Write,
      path: editor.path,
      data: encodeBytes(new TextEncoder().encode(editor.text)),
      revision: editor.revision,
    });
    if (!result.revision)
      throw new Error(i18n.t("serverFileBrowser.fileRevisionIsMissing"));
    setEditor({ ...editor, initial: editor.text, revision: result.revision });
  }
  async function create(folder: boolean, value: string) {
    const name = entryName(value);
    if (name === null) return;
    if (folder) {
      await manageFiles(server.id, {
        operation: FileOperation.Mkdir,
        path: join(directory, name),
      });
      await load(directory);
    } else {
      setEditor({
        path: join(directory, name),
        text: "",
        initial: "",
        revision: "absent",
      });
    }
  }
  async function rename(entry: FileEntry, value: string) {
    const name = entryName(value);
    if (name === null || name === entry.name) return;
    await manageFiles(server.id, {
      operation: FileOperation.Rename,
      path: join(directory, entry.name),
      destination: join(directory, name),
    });
    await load(directory, undefined, true);
  }
  function confirmDelete(items: FileEntry[]) {
    setDeleteError(null);
    setDeleting(items);
  }
  async function remove(items: FileEntry[]) {
    if (pending.current || !canDelete) return;
    pending.current = true;
    setBusy(true);
    setDeleteError(null);
    let remaining = items;
    try {
      for (const entry of items) {
        if (entry.kind === FileKind.Unsupported)
          throw new Error(t("serverFileBrowser.unableToDeleteThisEntry"));
        await manageFiles(server.id, {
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
      await load(directory, undefined, true);
      pending.current = false;
      setBusy(false);
    }
  }
  async function uploadFiles(files: File[]) {
    if (!canUpload || pending.current || !files.length) return;
    await perform(async () => {
      setFileOperationNotice(null);
      const controller = new AbortController();
      transfer.current = controller;
      const folder = directory;
      try {
        const outcomes = await runUploads({
          id: server.id,
          directory: folder,
          files,
          maxBytes: maxUploadBytes,
          resolve: createSession("upload"),
          signal: controller.signal,
          onProgress: (value) => {
            if (alive.current && !controller.signal.aborted) setProgress(value);
          },
        });
        if (alive.current) {
          const summary = summarizeFileOutcomes(outcomes);
          const failed = summary.failed > 0 || summary.unconfirmed > 0;
          let text: string | null = null;
          if (summary.unconfirmed > 0)
            text = t("fileUploads.completionUnconfirmed");
          else if (summary.failed > 0) text = t("fileUploads.someFailed");
          else if (summary.cancelled === 0)
            text = t("fileUploads.completed", { count: summary.completed });
          setFileOperationNotice({
            tone: failed
              ? "error"
              : summary.cancelled > 0 || summary.skipped > 0
                ? "info"
                : "success",
            text,
            outcomes,
            operation: "upload",
          });
        }
      } finally {
        transfer.current = null;
        if (alive.current) {
          setProgress(null);
          await load(folder);
        }
      }
    });
  }
  function cancelUpload() {
    if (!transfer.current || transfer.current.signal.aborted) return;
    setProgress((current) =>
      current ? { ...current, phase: FileUploadPhase.Cancelling } : null,
    );
    transfer.current.abort();
  }
  async function extract(entry: FileEntry, value: string) {
    const destination =
      value === "." || value === "./"
        ? directory
        : join(directory, entryName(value) ?? "");
    if (pending.current || !canWrite) return;
    pending.current = true;
    setBusy(true);
    setError(null);
    setFileOperationNotice(null);
    const controller = new AbortController();
    transfer.current = controller;
    try {
      const { outcomes, state: extractionState } = await extractArchive({
        id: server.id,
        source: join(directory, entry.name),
        destination,
        directory,
        resolve: createSession("extract"),
        signal: controller.signal,
        onProgress: (progress) => {
          if (alive.current) setArchiveProgress(progress);
        },
      });
      if (alive.current) {
        const summary = summarizeFileOutcomes(outcomes);
        let text: string | null = null;
        if (
          extractionState === BrowserPublicationStatus.Unconfirmed ||
          summary.unconfirmed > 0
        )
          text = t("fileExtraction.completionUnconfirmed");
        else if (summary.failed > 0) text = t("fileExtraction.someFailed");
        else if (
          extractionState !== ExtractionState.Cancelled &&
          summary.cancelled === 0
        )
          text = t("fileExtraction.finished");
        setFileOperationNotice({
          operation: "extract",
          outcomes,
          tone:
            summary.failed > 0 || summary.unconfirmed > 0
              ? "error"
              : summary.skipped > 0 ||
                  summary.cancelled > 0 ||
                  extractionState === ExtractionState.Cancelled
                ? "info"
                : "success",
          text,
        });
      }
    } finally {
      if (alive.current) {
        setArchiveProgress(undefined);
        await load(directory, undefined, true);
        setBusy(false);
      }
      pending.current = false;
      transfer.current = null;
    }
  }
  async function bulkSubmit(value: string) {
    if (!bulkAction || !canWrite || !actionEntries.length) return;
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    let completed = false;
    const controller = new AbortController();
    transfer.current = controller;
    try {
      if (archiving) {
        const name = entryName(value);
        if (!name) return;
        const published = await compressArchive({
          id: server.id,
          path: directory,
          paths: actionEntries.map((entry) => join(directory, entry.name)),
          destination: join(directory, name),
          signal: controller.signal,
          onProgress: (value) => {
            if (alive.current) setArchiveProgress(value);
          },
        });
        if (!published) return;
      } else {
        await moveFiles({
          serverID: server.id,
          directory,
          names: selectedEntries.map((entry) => entry.name),
          destination: value,
          onMoved: (name) => {
            if (alive.current)
              setSelected((current) => current.filter((item) => item !== name));
          },
        });
      }
      completed = true;
    } finally {
      await load(directory, undefined, !completed || !!archiveFolder);
      pending.current = false;
      transfer.current = null;
      if (alive.current) {
        setBusy(false);
        setArchiveProgress(undefined);
      }
    }
  }
  async function closeEditor() {
    if (!editor || busy) return;
    if (editor.text !== editor.initial && !(await confirmDiscard())) return;
    setEditor(null);
    void perform(() => load(directory));
  }

  return (
    <Panel
      className="server-file-browser"
      title={t("serverFileBrowser.files")}
      leading={
        <>
          {!editor && (
            <details className="file-sftp">
              <summary>{t("serverFileBrowser.sftpAccess")}</summary>
              <div className="file-sftp-content">
                <p>
                  {t(
                    "serverFileBrowser.connectWithAnSFTPClientUsingTheAddressAndPort",
                  )}
                </p>
                <DetailsList>
                  <DetailItem label={t("serverFileBrowser.username")}>
                    <code>{server.id}</code>
                  </DetailItem>
                  <DetailItem label={t("serverFileBrowser.password")}>
                    {t("serverFileBrowser.yourPersonalAPIToken")}
                  </DetailItem>
                  <DetailItem label={t("profile.keyLogin")}>
                    {t("profile.keyUsername", { server: server.id })}
                  </DetailItem>
                </DetailsList>
                <p>
                  <Trans
                    i18nKey="serverFileBrowser.createATokenFromInYourAccountMenuWithAnd"
                    t={t}
                    components={{
                      strong: <strong>{t("serverFileBrowser.apiKeys")}</strong>,
                      code: <code>{Permission.ServerView}</code>,
                      code2: <code>{Permission.ServerFilesRead}</code>,
                    }}
                  />
                </p>
              </div>
            </details>
          )}
          {progress && (
            <FileUploadProgress progress={progress} onCancel={cancelUpload} />
          )}
          {fileOperationNotice && (
            <>
              {fileOperationNotice.text && (
                <OperationBanner
                  tone={fileOperationNotice.tone}
                  onDismiss={() =>
                    setFileOperationNotice({
                      ...fileOperationNotice,
                      text: null,
                    })
                  }
                >
                  {fileOperationNotice.text}
                </OperationBanner>
              )}
              <FileResults
                outcomes={fileOperationNotice.outcomes}
                operation={fileOperationNotice.operation ?? "upload"}
              />
            </>
          )}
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
          <div className="file-toolbar">
            <Button
              type="button"
              variant="primary"
              aria-label={t("serverFileBrowser.uploadFiles")}
              title={t("serverFileBrowser.uploadFiles")}
              disabled={busy || loading || !canWrite || maxUploadBytes === null}
              onClick={() => uploadInput.current?.click()}
            >
              <NavigationIcon name="upload" />
              <span className="file-toolbar-label">
                {t("serverFileBrowser.uploadFiles")}
              </span>
            </Button>
            <Button
              disabled={busy || loading || !canWrite}
              aria-label={t("serverFileBrowser.createFile")}
              title={t("serverFileBrowser.createFile")}
              onClick={() => setCreating("file")}
            >
              <NavigationIcon name="file-plus" />
              <span className="file-toolbar-label">
                {t("serverFileBrowser.createFile")}
              </span>
            </Button>
            <Button
              disabled={busy || loading || !canWrite}
              aria-label={t("serverFileBrowser.createFolder")}
              title={t("serverFileBrowser.createFolder")}
              onClick={() => setCreating("folder")}
            >
              <NavigationIcon name="folder-plus" />
              <span className="file-toolbar-label">
                {t("serverFileBrowser.createFolder")}
              </span>
            </Button>
            <input
              ref={uploadInput}
              hidden
              type="file"
              multiple
              disabled={busy || loading || !canWrite || maxUploadBytes === null}
              aria-label={t("serverFileBrowser.uploadFiles")}
              onChange={(event) => {
                const files = Array.from(event.target.files ?? []);
                event.target.value = "";
                void uploadFiles(files);
              }}
            />
          </div>
        )
      }
      footerLeft={
        editor ? (
          <Button
            disabled={busy}
            onClick={() => {
              void closeEditor();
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
      {fileConflictDialog}
      <FileDropZone
        className="panel-content"
        enabled={canUpload}
        directory={directory}
        onFiles={(files) => {
          void uploadFiles(files);
        }}
        onError={setError}
      >
        {bulkAction && (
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
                    { count: actionEntries.length },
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
            onClose={() => setBulkAction(null)}
            onSubmit={bulkSubmit}
            busyContent={
              archiving &&
              (archiveProgress ? (
                <WorkProgress progress={archiveProgress} />
              ) : (
                <IndeterminateProgress label={t("fileCompression.preparing")} />
              ))
            }
            onCancelBusy={
              archiving ? () => transfer.current?.abort() : undefined
            }
          />
        )}
        {fileAction?.kind === "copy" && (
          <InputDialog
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
            onClose={() => setFileAction(null)}
            onSubmit={async (value) => {
              await manageFiles(server.id, {
                operation: FileOperation.Copy,
                path: join(directory, fileAction.entry.name),
                destination: value.startsWith("/")
                  ? value
                  : join(directory, value),
              });
              await load(directory, undefined, true);
            }}
          />
        )}
        {fileAction && fileAction.kind !== "copy" && (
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
            onCancelBusy={
              fileAction.kind !== "rename"
                ? () => transfer.current?.abort()
                : undefined
            }
            onClose={() => setFileAction(null)}
            onSubmit={(name) =>
              fileAction.kind === "rename"
                ? rename(fileAction.entry, name)
                : extract(fileAction.entry, name)
            }
          />
        )}
        {checksumPath && (
          <FileChecksum
            key={`${server.id}:${checksumPath}`}
            serverID={server.id}
            path={checksumPath}
            onClose={() => setChecksumPath(null)}
          />
        )}
        {archivePath && (
          <ArchiveBrowser
            key={`${server.id}:${archivePath}`}
            serverID={server.id}
            path={archivePath}
            onClose={() => setArchivePath(null)}
          />
        )}
        {permissionsEntries && (
          <FilePermissionsDialog
            entries={permissionsEntries}
            onClose={() => setPermissionsEntries(null)}
            onApply={async (mode, recursive) => {
              for (const [index, entry] of permissionsEntries.entries()) {
                try {
                  await manageFiles(server.id, {
                    operation: FileOperation.Chmod,
                    path: join(directory, entry.name),
                    mode,
                    ...(recursive && entry.kind === FileKind.Directory
                      ? { recursive: true }
                      : {}),
                  });
                } catch (cause) {
                  const remaining = permissionsEntries.slice(index);
                  setPermissionsEntries(remaining);
                  setSelected(remaining.map((item) => item.name));
                  await load(directory, undefined, true);
                  throw new Error(
                    t("serverFileBrowser.permissionsStopped", {
                      confirmed: index,
                      total: permissionsEntries.length,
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
              await load(directory);
            }}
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
          <InputDialog
            title={
              creating === "folder"
                ? t("serverFileBrowser.newFolder")
                : t("serverFileBrowser.newFile")
            }
            label={t("common.name")}
            description={t("serverFileBrowser.createIn", {
              directoryTheRoot:
                directory === "/"
                  ? t("serverFileBrowser.theRootFolder")
                  : directory,
            })}
            submitLabel={
              creating === "folder"
                ? t("serverFileBrowser.createFolder")
                : t("serverFileBrowser.createFile")
            }
            onClose={() => setCreating(null)}
            onSubmit={(name) => create(creating === "folder", name)}
          />
        )}
        {loadError && (entries.length > 0 || editor !== null) && (
          <InlineMessage role="alert">
            {loadError.message}
            <Button disabled={busy} onClick={retryListing}>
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
                onChange={(event) =>
                  setEditor({ ...editor, text: event.target.value })
                }
              />
            </FormField>
            {editor.text !== editor.initial && (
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
                onNavigate={(path) => void perform(() => load(path))}
              />
              <FileSearch
                key={`${server.id}:${directory}`}
                serverID={server.id}
                directory={directory}
                disabled={busy || loading}
                onReveal={(path) => {
                  const split = path.lastIndexOf("/") + 1;
                  void perform(() =>
                    load(
                      path.slice(0, split),
                      undefined,
                      false,
                      path.slice(split),
                    ),
                  );
                }}
              />
            </div>
            {drag.draggedIDs.length > 0 && (
              <p role="status" className="file-drag-status page-inset">
                {t("serverFileBrowser.draggingItems", {
                  count: drag.draggedIDs.length,
                })}
              </p>
            )}
            {staleSizes && (
              <InlineMessage tone="info">{t("fileUsage.stale")}</InlineMessage>
            )}
            {activeSizes?.partial && (
              <InlineMessage tone="info">
                {t("fileUsage.partial")}
              </InlineMessage>
            )}
            {partialFolder && (
              <InlineMessage tone="info">
                {t("fileSearch.partialFolder")}
              </InlineMessage>
            )}
            <MarqueeSelection selection={selection}>
              <Table
                className="file-list table-compact"
                aria-label={t("serverFileBrowser.files")}
                empty={loading || entries.length === 0}
                loading={loading}
                error={loadError?.message}
                onRetry={retryListing}
                resource={t("serverFileBrowser.files2")}
                emptyMessage={t("serverFileBrowser.thisFolderIsEmpty")}
              >
                <thead>
                  <tr>
                    {hasWritePermission && (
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
                    <th
                      className="table-actions"
                      aria-label={t("common.actions")}
                    />
                  </tr>
                </thead>
                <tbody ref={fileRows}>
                  {entries.map((entry) => (
                    <TableRow
                      key={entry.name}
                      {...(hasWritePermission
                        ? selection.rowProps(entry.name)
                        : {})}
                      {...(revealed?.name === entry.name
                        ? {
                            ...(!hasWritePermission && { tabIndex: -1 }),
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
                          : () => {
                              void perform(() => open(entry));
                            }
                      }
                    >
                      {hasWritePermission && (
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
                          {...(hasWritePermission
                            ? selection.activationProps(entry.name)
                            : {
                                onClick: () => {
                                  void perform(() => open(entry));
                                },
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
                      <td className="table-actions">
                        <FileRowActions
                          entry={entry}
                          busy={busy}
                          writable={canWrite}
                          onDownload={() => void perform(() => download(entry))}
                          onChecksum={() =>
                            setChecksumPath(join(directory, entry.name))
                          }
                          onArchive={
                            hasWritePermission
                              ? () =>
                                  setBulkAction({
                                    kind: "compress",
                                    folder: entry,
                                  })
                              : undefined
                          }
                          onExtract={
                            hasWritePermission
                              ? () => setFileAction({ kind: "extract", entry })
                              : undefined
                          }
                          onCopy={
                            hasWritePermission &&
                            canPerformServer(server, "readFiles")
                              ? () => setFileAction({ kind: "copy", entry })
                              : undefined
                          }
                          onRename={
                            hasWritePermission
                              ? () => setFileAction({ kind: "rename", entry })
                              : undefined
                          }
                          onDelete={
                            hasWritePermission && hasDeletePermission
                              ? () => confirmDelete([entry])
                              : undefined
                          }
                        />
                      </td>
                    </TableRow>
                  ))}
                </tbody>
              </Table>
            </MarqueeSelection>
            {hasWritePermission && (
              <div
                className="file-selection-bar page-inset"
                role="group"
                aria-label={t("common.actions")}
              >
                <span className="file-selection-count">
                  <span className="visually-hidden">
                    {t("serverFileBrowser.selectedCount", {
                      count: selectedEntries.length,
                    })}
                  </span>
                  <span className="file-selection-full" aria-hidden="true">
                    {t("serverFileBrowser.selectedCount", {
                      count: selectedEntries.length,
                    })}
                  </span>
                  <span className="file-selection-compact" aria-hidden="true">
                    {selectedEntries.length}
                  </span>
                </span>
                <ActionGroup className="file-bulk-actions">
                  <Button
                    aria-label={t("table.clearSelection")}
                    title={t("table.clearSelection")}
                    disabled={selection.disabled || !selectedEntries.length}
                    onClick={selection.clear}
                  >
                    <NavigationIcon name="close" />
                    <span className="file-action-label">
                      {t("table.clearSelection")}
                    </span>
                  </Button>
                  <Button
                    aria-label={fileActionLabels.permissions}
                    title={fileActionLabels.permissions}
                    disabled={busy || !canWrite || !selectedEntries.length}
                    onClick={() => setPermissionsEntries(selectedEntries)}
                  >
                    <NavigationIcon name="permissions" />
                    <span className="file-action-label">
                      {fileActionLabels.permissions}
                    </span>
                  </Button>
                  <Button
                    aria-label={fileActionLabels.move}
                    title={fileActionLabels.move}
                    disabled={busy || !canWrite || !selectedEntries.length}
                    onClick={() =>
                      setBulkAction({ kind: "move", destination: directory })
                    }
                  >
                    <NavigationIcon name="move" />
                    <span className="file-action-label">
                      {fileActionLabels.move}
                    </span>
                  </Button>
                  <Button
                    aria-label={fileActionLabels.archive}
                    title={fileActionLabels.archive}
                    disabled={busy || !canWrite || !selectedEntries.length}
                    onClick={() => setBulkAction({ kind: "compress" })}
                  >
                    <NavigationIcon name="compress" />
                    <span className="file-action-label">
                      {fileActionLabels.archive}
                    </span>
                  </Button>
                  {hasDeletePermission && (
                    <Button
                      className="file-bulk-delete"
                      aria-label={fileActionLabels.delete}
                      title={fileActionLabels.delete}
                      disabled={busy || !canDelete || !selectedEntries.length}
                      onClick={() => confirmDelete(selectedEntries)}
                    >
                      <NavigationIcon name="delete" />
                      <span className="file-action-label">
                        {fileActionLabels.delete}
                      </span>
                    </Button>
                  )}
                </ActionGroup>
              </div>
            )}
          </>
        )}
      </FileDropZone>
    </Panel>
  );
}
