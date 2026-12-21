import { lazy, Suspense } from "react";
import { useTranslation } from "react-i18next";
import type { PluginPage } from "../api/pluginPages";
import type { Server } from "../api/servers";
import { ContentState } from "../components/layout/ContentState";
import { useSidebarPluginPages } from "../hooks/usePluginPages";
import { pluginPagePath } from "./pluginPagePath";

const PluginPageFrame = lazy(() =>
  import("../components/plugins/PluginPageFrame").then((m) => ({
    default: m.PluginPageFrame,
  })),
);

export function SidebarPluginRoute({ path }: { path: string }) {
  const pages = useSidebarPluginPages();
  return <PluginPageRoute pages={pages} path={path} />;
}

export function PluginPageRoute({
  pages,
  path,
  server,
}: {
  pages: PluginPage[] | null;
  path: string;
  server?: Pick<Server, "id" | "name">;
}) {
  const { t } = useTranslation();
  const loading = <ContentState loading resource={t("plugins.extension")} />;
  if (!pages) return loading;
  const page = pages.find((entry) => pluginPagePath(entry) === path);
  if (!page)
    return (
      <ContentState
        emptyIcon="plugins"
        emptyMessage={t("plugins.pageUnavailable")}
      />
    );
  return (
    <Suspense fallback={loading} key={`${path}:${page.revision}`}>
      {server ? (
        <PluginPageFrame
          page={page}
          serverID={server.id}
          serverName={server.name}
        />
      ) : (
        <PluginPageFrame page={page} />
      )}
    </Suspense>
  );
}
