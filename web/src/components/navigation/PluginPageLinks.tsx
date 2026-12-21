import { useTranslation } from "react-i18next";
import type { PluginPage } from "../../api/pluginPages";
import { pluginPagePath } from "../../routing/pluginPagePath";
import { NavigationIcon } from "./NavigationIcon";
import "./plugin-page-links.css";

export function PluginPageLinks({
  pages,
  current,
  serverID,
  onNavigate,
}: {
  pages: PluginPage[] | null;
  current: string | undefined;
  serverID?: string;
  onNavigate?: (() => void) | undefined;
}) {
  const { t } = useTranslation();
  if (!pages?.length) return null;
  const sidebar = serverID === undefined;
  const prefix = sidebar ? "#" : `#servers/${encodeURIComponent(serverID)}/`;
  return pages.map((page) => {
    const path = pluginPagePath(page);
    return (
      <a
        key={path}
        href={`${prefix}${path}`}
        className={
          sidebar ? "navigation-link plugin-page-link" : "plugin-page-link"
        }
        onClick={onNavigate}
        aria-current={current === path ? "page" : undefined}
      >
        <NavigationIcon name="plugins" />
        <span>
          <bdi>{page.name}</bdi>
          <small>
            {t("plugins.extension")} · <bdi>{page.plugin_name}</bdi>
          </small>
        </span>
      </a>
    );
  });
}
