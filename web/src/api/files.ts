import { RequestTimeout } from "../config/policies";
import {
  CompressionState,
  ExtractionState,
  ExtractionOutcomeStatus,
  FileKind,
  FileOperation,
} from "../contracts/domains";
import i18n from "../i18n";
import { apiFetch, readJSON, apiJSON } from "./client";
import {
  UnknownArchiveState,
  type FileEntry,
  type FileRequest,
  type FileResult,
} from "./fileTypes";
export type {
  FileEntry,
  FileRequest,
  FileResult,
  ExtractionStatus,
  ExtractionConflict,
  ExtractionChoice,
  ExtractionOutcome,
  PublicationStatus,
} from "./fileTypes";

export const FILE_LIMIT = 1024 * 1024;
export const FILE_TRANSFER_LIMIT = 100 * 1024 ** 3;
const compressionStates = new Set(Object.values(CompressionState));
const extractionStates = new Set(Object.values(ExtractionState));
const extractionOutcomes = new Set(Object.values(ExtractionOutcomeStatus));

export async function uploadLimit(
  id: string,
  signal: AbortSignal,
): Promise<number> {
  const body = await readJSON<{ max_upload_bytes: number }>(
    await apiFetch(`/api/v1/servers/${encodeURIComponent(id)}/files/limits`, {
      signal,
    }),
  );
  if (
    !Number.isSafeInteger(body.max_upload_bytes) ||
    body.max_upload_bytes < FILE_LIMIT ||
    body.max_upload_bytes > FILE_TRANSFER_LIMIT
  )
    throw new Error(i18n.t("files.unexpectedUploadLimitResponse"));
  return body.max_upload_bytes;
}

export function fileExtension(name: string): string {
  return (
    /\.(tar\.gz|tar\.bz2|tar\.xz|[^.]+)$/i.exec(name)?.[1]?.toLowerCase() ?? ""
  );
}

// Filename hints avoid fetching known binary formats just to reject them.
// Unknown formats still go through the editor's UTF-8 and NUL checks.
export function canOpenFile(entry: FileEntry): boolean {
  if (entry.kind === FileKind.Directory) return true;
  if (entry.kind !== FileKind.File || entry.size > FILE_LIMIT) return false;
  return !new Set([
    "jar",
    "class",
    "zip",
    "gz",
    "tgz",
    "tar",
    "tar.gz",
    "tar.bz2",
    "tar.xz",
    "bz2",
    "xz",
    "7z",
    "rar",
    "zst",
    "png",
    "jpg",
    "jpeg",
    "gif",
    "webp",
    "ico",
    "bmp",
    "pdf",
    "exe",
    "dll",
    "so",
    "bin",
    "dat",
    "mca",
    "mcr",
    "nbt",
    "db",
    "sqlite",
    "sqlite3",
    "ogg",
    "mp3",
    "wav",
    "mp4",
    "webm",
    "woff",
    "woff2",
    "ttf",
  ]).has(fileExtension(entry.name));
}

type FileWrite =
  | { operation: FileOperation.Write; path: string; data: string }
  | { operation: FileOperation.UploadBegin; path: string; size: number };

// The API allows blind writes, but the browser must match an observed revision
// or explicitly require a new destination (null).
export function requestFileWrite(
  id: string,
  input: FileWrite,
  revision: string | null,
  signal?: AbortSignal,
): Promise<FileResult> {
  return requestFiles(id, input, signal, {
    headers:
      revision === null
        ? { "If-None-Match": "*" }
        : { "If-Match": `"${revision}"` },
  });
}

export function manageFiles(
  id: string,
  input: FileRequest & {
    operation: Exclude<FileOperation, FileWrite["operation"]>;
  },
  signal?: AbortSignal,
): Promise<FileResult> {
  return requestFiles(id, input, signal);
}

async function requestFiles(
  id: string,
  input: FileRequest,
  signal?: AbortSignal,
  options?: Pick<RequestInit, "headers">,
): Promise<FileResult> {
  const timeout =
    input.operation === FileOperation.Compress ||
    input.operation === FileOperation.Extract ||
    input.operation === FileOperation.ExtractStart
      ? RequestTimeout.Archive
      : input.operation === FileOperation.Checksum ||
          input.operation === FileOperation.Copy
        ? RequestTimeout.Default
        : RequestTimeout.Read;
  const body = await readJSON<FileResult | null>(
    await apiJSON(`/api/v1/servers/${encodeURIComponent(id)}/files`, input, {
      ...options,
      signal: signal
        ? AbortSignal.any([signal, AbortSignal.timeout(timeout)])
        : AbortSignal.timeout(timeout),
    }),
  );
  if (
    body?.server_id !== id ||
    typeof body.path !== "string" ||
    (body.entries !== undefined && !Array.isArray(body.entries)) ||
    (input.operation === FileOperation.List && !body.path.endsWith("/")) ||
    (input.operation === FileOperation.Checksum &&
      (body.path !== input.path ||
        typeof body.sha256 !== "string" ||
        body.sha256.length !== 64 ||
        !/^[0-9a-f]+$/.test(body.sha256))) ||
    ((input.operation === FileOperation.ArchiveBrowse ||
      input.operation === FileOperation.DiskUsage) &&
      (body.path !== input.path ||
        (body.entries?.length ?? 0) >
          (input.operation === FileOperation.DiskUsage ? 4096 : 1000) ||
        body.entries?.some(
          (entry) =>
            (entry.kind !== FileKind.Directory &&
              entry.kind !== FileKind.File) ||
            entry.size < 0 ||
            entry.name.includes("\\") ||
            entry.name
              .split("/")
              .some((part) => !part || part === "." || part === ".."),
        ))) ||
    (input.operation === FileOperation.Search &&
      (body.path !== input.path ||
        body.entries?.some(
          (entry) =>
            entry.kind !== FileKind.File ||
            entry.name.includes("\\") ||
            entry.name
              .split("/")
              .some((part) => !part || part === "." || part === ".."),
        )))
  )
    throw new Error(i18n.t("files.unexpectedFileResponse"));
  if (input.operation.startsWith("compress.")) {
    const status = body.compression;
    if (!status || status.id !== input.compression?.id)
      throw new Error(i18n.t("files.unexpectedFileResponse"));
    if (!compressionStates.has(status.state))
      throw new UnknownArchiveState(i18n.t("fileCompression.unconfirmed"));
  }
  if (input.operation.startsWith("extract.")) {
    const status = body.extraction;
    if (!status || status.id !== input.extraction?.id)
      throw new Error(i18n.t("files.unexpectedFileResponse"));
    if (!extractionStates.has(status.state))
      throw new UnknownArchiveState(
        i18n.t("fileExtraction.completionUnconfirmed"),
      );
    if (
      !Array.isArray(status.outcomes) ||
      status.outcomes.some(
        (row: (typeof status.outcomes)[number] | null) =>
          !row || !extractionOutcomes.has(row.status),
      )
    )
      throw new UnknownArchiveState(
        i18n.t("fileExtraction.completionUnconfirmed"),
      );
  }
  return body;
}

export function encodeBytes(bytes: Uint8Array): string {
  if (bytes.length > FILE_LIMIT)
    throw new Error(
      i18n.t("files.textEditsAndIndividualUploadChunksAreLimitedTo1"),
    );
  let binary = "";
  for (let index = 0; index < bytes.length; index += 8192)
    binary += String.fromCharCode(...bytes.subarray(index, index + 8192));
  return btoa(binary);
}

export function decodeBytes(value: string): Uint8Array<ArrayBuffer> {
  const binary = atob(value);
  return Uint8Array.from(binary, (char) => char.charCodeAt(0));
}
