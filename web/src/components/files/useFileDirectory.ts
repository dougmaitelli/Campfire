import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { API_READ_TIMEOUT_MS } from "../../api/client";
import { manageFiles, uploadLimit, type FileEntry } from "../../api/files";
import { FileKind, FileOperation } from "../../contracts/domains";
import i18n from "../../i18n";
import { sizedListing } from "./folderSizes";
import type { useFileEditor } from "./useFileEditor";
import type { FileOperations } from "./useFileOperations";
import { useFolderSizes } from "./useFolderSizes";

export function useFileDirectory(
  serverID: string,
  hasWritePermission: boolean,
  initialFile: string | undefined,
  { editor, openFile }: ReturnType<typeof useFileEditor>,
  { alive, setError, finishInitialLoad, perform }: FileOperations,
) {
  const [directory, setDirectory] = useState("/");
  const [listed, setEntries] = useState<FileEntry[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [partialFolder, setPartialFolder] = useState(false);
  const [revealed, setRevealed] = useState<{ name: string } | null>(null);
  const { sizes: activeSizes, stale: staleSizes } = useFolderSizes(
    serverID,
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
  const [loading, setLoading] = useState(true);
  const [maxUploadBytes, setMaxUploadBytes] = useState<number | null>(null);
  const [loadError, setLoadError] = useState<{
    path: string;
    reveal?: string | undefined;
    message: string;
  } | null>(null);

  const load = useCallback(
    (
      path: string,
      signal?: AbortSignal,
      preserveSelection = false,
      reveal?: string,
    ) =>
      manageFiles(
        serverID,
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
    [serverID, alive, setError],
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
            serverID,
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
          finishInitialLoad();
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [
    load,
    serverID,
    hasWritePermission,
    initialFile,
    openFile,
    setError,
    finishInitialLoad,
  ]);

  function refresh(selection: "clear" | "preserve") {
    return load(directory, undefined, selection === "preserve");
  }

  function reveal(path: string) {
    const split = path.lastIndexOf("/") + 1;
    void perform(() =>
      load(path.slice(0, split), undefined, false, path.slice(split)),
    );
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

  const selectable = entries.filter(
    (entry) => entry.kind !== FileKind.Unsupported,
  );
  const selectedNames = new Set(selected);
  const selectedEntries = selectable.filter((entry) =>
    selectedNames.has(entry.name),
  );
  return {
    location: { serverID, directory, refresh, setSelected },
    entries,
    selectable,
    selected,
    selectedEntries,
    staleSizes,
    partialFolder,
    fileRows,
    revealedName: revealed?.name,
    loading,
    maxUploadBytes,
    loadError,
    load,
    reveal,
    retryListing,
  };
}

export type FileLocation = ReturnType<typeof useFileDirectory>["location"];
