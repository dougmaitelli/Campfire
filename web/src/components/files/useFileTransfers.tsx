import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { FileEntry } from "../../api/files";
import type { WorkProgress } from "../../api/workProgress";
import {
  BrowserPublicationStatus,
  ExtractionState,
  FileUploadPhase,
} from "../../contracts/domains";
import { OperationBanner } from "../status/OperationBanner";
import { compressArchive } from "./compressArchive";
import { extractArchive, type ExtractionResult } from "./extractArchive";
import { entryName, join } from "./fileBrowserPaths";
import { summarizeFileOutcomes, type FileOutcome } from "./fileOutcomes";
import { FileResults } from "./FileResults";
import { FileUploadProgress } from "./FileUploadProgress";
import { moveFiles } from "./moveFiles";
import { uploadFiles as runUploads } from "./uploadFiles";
import type { UploadProgress } from "./uploadTypes";
import { useFileConflicts } from "./useFileConflicts";
import type { FileLocation } from "./useFileDirectory";
import type { FileOperations } from "./useFileOperations";

export type BulkAction =
  | { kind: "compress"; folder?: FileEntry }
  | { kind: "move"; destination: string };

export function useFileTransfers(
  { serverID, directory, refresh, setSelected }: FileLocation,
  { alive, perform, begin, finish, setError }: FileOperations,
  canWrite: boolean,
) {
  const { t } = useTranslation();
  const transfer = useRef<AbortController | null>(null);
  const [progress, setProgress] = useState<UploadProgress | null>(null);
  const [archiveProgress, setArchiveProgress] = useState<WorkProgress>();
  const [fileOperationNotice, setFileOperationNotice] = useState<{
    tone: "info" | "success" | "error";
    text: string | null;
    outcomes: FileOutcome[];
    operation: "upload" | "extract";
  } | null>(null);
  const { createSession, dialog: fileConflictDialog } = useFileConflicts();
  useEffect(() => {
    return () => transfer.current?.abort();
  }, []);

  function startTransfer() {
    const controller = new AbortController();
    transfer.current = controller;
    return controller;
  }

  function reportArchiveProgress(progress: WorkProgress | undefined) {
    if (alive.current) setArchiveProgress(progress);
  }

  function reportResults(
    outcomes: FileOutcome[],
    extractionState?: ExtractionResult["state"],
  ) {
    const summary = summarizeFileOutcomes(outcomes);
    const extracting = extractionState !== undefined;
    const cancelled =
      summary.cancelled > 0 || extractionState === ExtractionState.Cancelled;
    let text: string | null = null;
    if (
      extractionState === BrowserPublicationStatus.Unconfirmed ||
      summary.unconfirmed > 0
    )
      text = t(
        extracting
          ? "fileExtraction.completionUnconfirmed"
          : "fileUploads.completionUnconfirmed",
      );
    else if (summary.failed > 0)
      text = t(
        extracting ? "fileExtraction.someFailed" : "fileUploads.someFailed",
      );
    else if (!cancelled)
      text = extracting
        ? t("fileExtraction.finished")
        : t("fileUploads.completed", { count: summary.completed });
    setFileOperationNotice({
      tone:
        summary.failed > 0 || summary.unconfirmed > 0
          ? "error"
          : cancelled || summary.skipped > 0
            ? "info"
            : "success",
      text,
      outcomes,
      operation: extracting ? "extract" : "upload",
    });
  }

  function uploadFiles(files: File[], maxBytes: number) {
    if (!files.length) return;
    void perform(async () => {
      setFileOperationNotice(null);
      const controller = startTransfer();
      try {
        const outcomes = await runUploads({
          id: serverID,
          directory,
          files,
          maxBytes,
          resolve: createSession("upload"),
          signal: controller.signal,
          onProgress: (value) => {
            if (alive.current && !controller.signal.aborted) setProgress(value);
          },
        });
        if (alive.current) reportResults(outcomes);
      } finally {
        transfer.current = null;
        if (alive.current) {
          setProgress(null);
          await refresh("clear");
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
    if (!canWrite || !begin()) return;
    setError(null);
    setFileOperationNotice(null);
    const controller = startTransfer();
    try {
      const { outcomes, state: extractionState } = await extractArchive({
        id: serverID,
        source: join(directory, entry.name),
        destination,
        directory,
        resolve: createSession("extract"),
        signal: controller.signal,
        onProgress: reportArchiveProgress,
      });
      if (alive.current) reportResults(outcomes, extractionState);
    } finally {
      if (alive.current) {
        setArchiveProgress(undefined);
        await refresh("preserve");
      }
      finish();
      transfer.current = null;
    }
  }

  async function bulkSubmit(
    bulkAction: BulkAction,
    selectedEntries: FileEntry[],
    value: string,
  ) {
    const archiving = bulkAction.kind === "compress";
    const archiveFolder = archiving ? bulkAction.folder : undefined;
    const actionEntries = archiveFolder ? [archiveFolder] : selectedEntries;
    if (!canWrite || !actionEntries.length || !begin()) return;
    let completed = false;
    const controller = startTransfer();
    try {
      if (archiving) {
        const name = entryName(value);
        if (!name) return;
        const published = await compressArchive({
          id: serverID,
          path: directory,
          paths: actionEntries.map((entry) => join(directory, entry.name)),
          destination: join(directory, name),
          signal: controller.signal,
          onProgress: reportArchiveProgress,
        });
        if (!published) return;
      } else {
        await moveFiles({
          serverID,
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
      await refresh(!completed || archiveFolder ? "preserve" : "clear");
      finish();
      transfer.current = null;
      if (alive.current) setArchiveProgress(undefined);
    }
  }

  return {
    uploadFiles,
    extract,
    bulkSubmit,
    archiveProgress,
    cancelArchive: () => transfer.current?.abort(),
    fileConflictDialog,
    status: (
      <>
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
              operation={fileOperationNotice.operation}
            />
          </>
        )}
      </>
    ),
  };
}

export type FileTransfers = ReturnType<typeof useFileTransfers>;
