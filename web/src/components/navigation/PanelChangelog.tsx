import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ExternalLink } from "lucide-react";
import { API_READ_TIMEOUT_MS } from "../../api/client";
import {
  acknowledgePanelChangelog,
  reservePanelChangelog,
  panelReleaseURL,
  type PanelRelease,
} from "../../api/panelUpdate";
import { StorageKey } from "../../config/browser";
import { randomUUID } from "../../utils/randomUUID";
import { Button } from "../forms/Button";
import { BaseDialog } from "../layout/BaseDialog";
import "./panel-changelog.css";

// Hand the reservation to the next document only when leaving this one.
// Keeping it out of storage while open prevents new tabs copying the ID.
function changelogTab(signal: AbortSignal) {
  let tab: string;
  try {
    tab = sessionStorage.getItem(StorageKey.ChangelogTab) ?? randomUUID();
    sessionStorage.removeItem(StorageKey.ChangelogTab);
  } catch {
    return randomUUID();
  }
  window.addEventListener(
    "pagehide",
    () => {
      try {
        sessionStorage.setItem(StorageKey.ChangelogTab, tab);
      } catch {
        // Without storage an abandoned reservation expires on the server.
      }
    },
    { signal },
  );
  return tab;
}

export function PanelChangelog({ version }: { version: string }) {
  const { t } = useTranslation();
  const [release, setRelease] = useState<PanelRelease>();
  const viewer = useRef<{ tab: string; stop: () => void } | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    let timer: number;
    function stop() {
      window.clearTimeout(timer);
      controller.abort();
    }
    async function reserve(tab: string) {
      const signal = AbortSignal.any([
        controller.signal,
        AbortSignal.timeout(API_READ_TIMEOUT_MS),
      ]);
      try {
        const notes = await reservePanelChangelog(version, tab, signal);
        if (controller.signal.aborted) return;
        setRelease(notes);
        if (!notes) return stop();
        timer = window.setTimeout(
          () => void reserve(tab),
          notes.refresh_after * 1000,
        );
      } catch {
        // Leave an open dialog readable. No failed request consumes the notice.
      }
    }
    const frame = requestAnimationFrame(() => {
      const tab = changelogTab(controller.signal);
      viewer.current = { tab, stop };
      void reserve(tab);
    });
    return () => {
      cancelAnimationFrame(frame);
      stop();
    };
  }, [version]);

  if (!release) return null;
  function close() {
    const current = viewer.current!;
    current.stop();
    setRelease(undefined);
    // A failed acknowledgment leaves the release pending for the next open.
    void acknowledgePanelChangelog(version, current.tab).catch(() => undefined);
  }
  return (
    <BaseDialog
      className="confirm-dialog panel-changelog"
      heading={t("panelChangelog.heading", { version })}
      onClose={close}
      busy={false}
      portal
    >
      {release.sections?.length ? (
        <div
          className="panel-changelog-notes"
          role="region"
          aria-label={t("panelChangelog.changes")}
          tabIndex={0}
        >
          {release.sections.map(({ title, changes }) => (
            <section key={title}>
              <h3>{title}</h3>
              <ul>
                {changes.map((change, index) => (
                  <li key={index}>{change}</li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      ) : (
        <p>{t("panelChangelog.noNotes")}</p>
      )}
      <div className="confirm-dialog-actions">
        <a href={panelReleaseURL(version)} target="_blank" rel="noreferrer">
          {t("sidebar.releaseNotes")}
          <ExternalLink size={15} aria-hidden="true" />
        </a>
        <Button variant="primary" onClick={close}>
          {t("panelChangelog.gotIt")}
        </Button>
      </div>
    </BaseDialog>
  );
}
