import type { FileEntry, FileResult } from "../../api/files";
import { FileKind } from "../../contracts/domains";

type Measurement = Pick<FileEntry, "folder_bytes" | "size_partial">;
export interface FolderSizes {
  root: string;
  partial: boolean;
  folders: Map<string, Measurement>;
}
export function indexFolderSizes(result: FileResult): FolderSizes {
  const folders = new Map<string, Measurement>();
  for (const entry of result.entries ?? [])
    if (entry.kind === FileKind.Directory)
      folders.set(entry.name, {
        ...(entry.folder_bytes !== undefined && {
          folder_bytes: entry.folder_bytes,
        }),
        ...(entry.size_partial && { size_partial: true }),
      });
  return { root: result.path, partial: !!result.incomplete, folders };
}
export function sizedListing(
  listed: FileEntry[],
  measured: Map<string, Measurement> | undefined,
) {
  if (!measured) return listed;
  return listed.map((entry) => {
    if (entry.kind !== FileKind.Directory) return entry;
    const current = { ...entry };
    delete current.folder_bytes;
    delete current.size_partial;
    return Object.assign(current, measured.get(entry.name));
  });
}
