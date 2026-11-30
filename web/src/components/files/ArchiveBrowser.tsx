import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileKind, FileOperation } from "../../contracts/domains";
import { manageFiles, type FileEntry } from "../../api/files";
import { formatBytes } from "../../utils/formatBytes";
import { FileBreadcrumbs } from "./FileBreadcrumbs";
import { BaseDialog } from "../layout/BaseDialog";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";
import { NavigationIcon } from "../navigation/NavigationIcon";
import "./archive-browser.css";

export function ArchiveBrowser({
  serverID,
  path,
  onClose,
}: {
  serverID: string;
  path: string;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [entries, setEntries] = useState<FileEntry[]>();
  const [error, setError] = useState("");
  const [folder, setFolder] = useState("");
  const [attempt, retry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    void manageFiles(
      serverID,
      { operation: FileOperation.ArchiveBrowse, path },
      controller.signal,
    )
      .then((r) => {
        if (!controller.signal.aborted) setEntries(r.entries ?? []);
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted)
          setError(
            err instanceof Error ? err.message : t("archiveBrowser.failed"),
          );
      });
    return () => controller.abort();
  }, [path, serverID, attempt, t]);
  const children = entries
    ?.filter((e) => e.name.slice(0, e.name.lastIndexOf("/") + 1) === folder)
    .sort(
      (a, b) =>
        Number(b.kind === FileKind.Directory) -
        Number(a.kind === FileKind.Directory),
    );
  return (
    <BaseDialog
      portal
      busy={false}
      onClose={onClose}
      initialFocus="button"
      className="confirm-dialog archive-browser"
      heading={t("archiveBrowser.title", { name: path.split("/").at(-1) })}
    >
      {error ? (
        <>
          <InlineMessage role="alert">{error}</InlineMessage>
          <Button
            onClick={() => {
              setError("");
              setEntries(undefined);
              setFolder("");
              retry((v) => v + 1);
            }}
          >
            {t("common.retry")}
          </Button>
        </>
      ) : !children ? (
        <p role="status">{t("common.loading")}</p>
      ) : (
        <>
          <FileBreadcrumbs
            directory={`/${folder}`}
            rootLabel={path.split("/").at(-1) ?? path}
            label={t("archiveBrowser.directory")}
            onNavigate={(directory) => setFolder(directory.slice(1))}
          />
          {children.length ? (
            <ul>
              {children.map((e) => (
                <li key={e.name}>
                  <NavigationIcon
                    name={e.kind === FileKind.Directory ? "folder" : "file"}
                  />
                  {e.kind === FileKind.Directory ? (
                    <button
                      type="button"
                      className="file-breadcrumb"
                      onClick={() => setFolder(e.name + "/")}
                    >
                      {e.name.slice(folder.length)}
                    </button>
                  ) : (
                    <>
                      <span>{e.name.slice(folder.length)}</span>
                      <span>{formatBytes(e.size)}</span>
                    </>
                  )}
                </li>
              ))}
            </ul>
          ) : (
            <p role="status">{t("archiveBrowser.empty")}</p>
          )}
        </>
      )}
    </BaseDialog>
  );
}
