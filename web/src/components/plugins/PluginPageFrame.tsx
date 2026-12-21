import {
  useCallback,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";
import {
  getPluginDocument,
  pluginPageURL,
  type PluginPage,
} from "../../api/pluginPages";
import type { PluginActionSummary } from "../../api/plugins";
import { RequestTimeout } from "../../config/policies";
import { useConfirmationFor } from "../../hooks/useConfirmation";
import { useResourceDetails } from "../../hooks/useResourceDetails";
import { ContentState } from "../layout/ContentState";
import { PageHeader } from "../layout/PageHeader";
import { connectPluginPage, type PageFailure } from "./pluginPageBridge";
import shell from "./pluginPageShell.html?raw";
import "./plugin-page.css";

interface PageProps {
  page: PluginPage;
  serverID?: string;
  serverName?: string;
}

export function PluginPageFrame(props: PageProps) {
  const { page, serverID } = props;
  const url = pluginPageURL(page, serverID);
  return <PageSession key={`${url}:${page.revision}`} {...props} url={url} />;
}

function PageSession({ url, ...props }: PageProps & { url: string }) {
  const { page, serverID } = props;
  const { t } = useTranslation();
  const { revision } = page;
  const load = useCallback(
    (signal: AbortSignal) => getPluginDocument(url, revision, signal),
    [url, revision],
  );
  const { data, error, refresh } = useResourceDetails(load);
  const [failure, setFailure] = useState<PageFailure>();

  const plugin = `${page.plugin_name} (${page.plugin_id})`;
  const attribution = t("plugins.pageAttribution", { plugin });
  return (
    <section className="plugin-page">
      {serverID ? (
        <header className="page-inset">
          <h2>{page.name}</h2>
          <p className="page-description">{attribution}</p>
        </header>
      ) : (
        <PageHeader title={page.name} description={attribution} />
      )}
      <div className="page-inset">
        {failure ? (
          <ContentState
            resource={page.name}
            error={t(`plugins.pageFailure.${failure}`)}
            onRetry={() => {
              setFailure(undefined);
              refresh();
            }}
          />
        ) : data ? (
          <PluginDocument
            {...props}
            html={data}
            plugin={plugin}
            fail={setFailure}
          />
        ) : (
          <ContentState
            resource={page.name}
            loading={!error}
            error={error}
            onRetry={refresh}
          />
        )}
      </div>
    </section>
  );
}

function PluginDocument({
  page,
  serverID,
  serverName,
  html,
  plugin,
  fail,
}: PageProps & {
  html: string;
  plugin: string;
  fail: (reason: PageFailure) => void;
}) {
  const { t } = useTranslation();
  const frame = useRef<HTMLIFrameElement>(null);
  const { confirm, dialog } = useConfirmationFor<PluginActionSummary>(
    (action) => ({
      title: t("plugins.runOnServer"),
      description: [
        t("plugins.pageActionConfirm", {
          action: `${action.name} (${action.id})`,
          plugin,
          server: `${serverName} (${serverID})`,
        }),
        action.description,
      ]
        .filter(Boolean)
        .join(" "),
      warning: true,
      confirmLabel: t("schedulesPage.runNow"),
    }),
  );

  // Cover both a missing shell load and a missing guest handshake. A retry
  // mounts a fresh frame and confirmation scope, never reuses an old port.
  const connect = useEffectEvent((target: Window, ready: () => void) =>
    connectPluginPage(target, page, serverID, html, confirm, ready, fail),
  );
  useLayoutEffect(() => {
    const element = frame.current!;
    let close: (() => void) | undefined;
    const timer = window.setTimeout(() => fail("timeout"), RequestTimeout.Read);
    function load() {
      if (close || !element.contentWindow) {
        fail("interrupted");
        return;
      }
      close = connect(element.contentWindow, () => clearTimeout(timer));
    }
    element.addEventListener("load", load);
    return () => {
      clearTimeout(timer);
      element.removeEventListener("load", load);
      close?.();
    };
  }, [fail]);

  return (
    <>
      <iframe
        ref={frame}
        title={page.name}
        sandbox="allow-scripts"
        referrerPolicy="no-referrer"
        allow="camera 'none'; microphone 'none'; geolocation 'none'; display-capture 'none'; clipboard-read 'none'; clipboard-write 'none'; fullscreen 'none'; payment 'none'"
        srcDoc={shell}
      />
      {dialog}
    </>
  );
}
