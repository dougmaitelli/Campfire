import { useEffect, useState } from "react";
import { APIError } from "../../api/client";
import { manageFiles, type FileEntry } from "../../api/files";
import { FileKind, FileOperation } from "../../contracts/domains";
import { indexFolderSizes, type FolderSizes } from "./folderSizes";

// Directory listings own the rows. Measurements are a best-effort overlay:
// they never block browsing, change selection or replace regular-file metadata.
export function useFolderSizes(
  server: string,
  directory: string,
  listed: FileEntry[],
  enabled: boolean,
) {
  const [last, setLast] = useState<FolderSizes | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const [unsupportedServer, setUnsupportedServer] = useState<string | null>(
    null,
  );
  useEffect(() => {
    if (
      unsupportedServer === server ||
      !enabled ||
      !listed.some((e) => e.kind === FileKind.Directory)
    )
      return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    let running = false;
    const active = () => !controller.signal.aborted && !document.hidden;
    async function refresh() {
      if (timer !== undefined) clearTimeout(timer);
      if (!active() || running) return;
      running = true;
      let wait = 60000;
      try {
        const result = await manageFiles(
          server,
          { operation: FileOperation.DiskUsage, path: directory },
          controller.signal,
        );
        if (!controller.signal.aborted) {
          setLast(indexFolderSizes(result));
          setFailed(null);
          wait = Math.min(
            60000,
            Math.max(1000, result.refresh_after_ms ?? 60000),
          );
        }
      } catch (error) {
        if (!controller.signal.aborted) {
          if (
            error instanceof APIError &&
            error.code === "unsupported_capability"
          ) {
            setUnsupportedServer(server);
          } else setFailed(directory);
        }
      } finally {
        running = false;
        if (active()) timer = setTimeout(() => void refresh(), wait);
      }
    }
    const visible = () => {
      if (!document.hidden) void refresh();
      else if (timer !== undefined) clearTimeout(timer);
    };
    void refresh();
    document.addEventListener("visibilitychange", visible);
    return () => {
      controller.abort();
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", visible);
    };
  }, [server, directory, listed, enabled, unsupportedServer]);
  const sizes = last?.root === directory ? last : null;
  return {
    sizes,
    stale:
      (failed === directory || unsupportedServer === server) &&
      (!!sizes?.folders.size ||
        listed.some((e) => e.folder_bytes !== undefined)),
  };
}
