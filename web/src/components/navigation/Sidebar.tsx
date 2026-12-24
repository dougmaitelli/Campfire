import { useTranslation } from "react-i18next";
import { panelReleaseURL } from "../../api/panelUpdate";
import { navigation } from "../../routing/navigation";
import { canAccessPage, routeRegistry } from "../../routing/routeRegistry";
import type { NavigationItem } from "../../routing/navigation";
import { NavigationIcon } from "./NavigationIcon";
import { PluginPageLinks } from "./PluginPageLinks";
import { useSidebarPluginPages } from "../../hooks/usePluginPages";
import { CampfireMark } from "./CampfireMark";
import { useAuthentication } from "../../hooks/useAuthentication";
import { usePanelUpdate } from "../../hooks/usePanelUpdate";
import { AccountMenu } from "./AccountMenu";
import { Button } from "../forms/Button";
import { formatVersion } from "../../utils/formatVersion";
import "./sidebar.css";

export function Sidebar({
  page,
  onNavigate,
  onClose,
  className,
}: {
  page: NavigationItem;
  onNavigate?: () => void;
  onClose?: () => void;
  className?: string;
}) {
  const { t } = useTranslation();
  const auth = useAuthentication();
  const availableVersion = usePanelUpdate();
  const pages = useSidebarPluginPages();
  return (
    <aside className={className ? `sidebar ${className}` : "sidebar"}>
      <div className="sidebar-header">
        <div className="sidebar-brand">
          <a
            className="brand"
            href="#dashboard"
            aria-label={t("sidebar.campfireDashboard")}
            onClick={onNavigate}
          >
            <span className="brand-mark">
              <CampfireMark />
            </span>
            <span className="brand-text">
              <span>{t("sidebar.campfire")}</span>
              {auth.session?.version && (
                <span className="brand-version" title={auth.session.version}>
                  {formatVersion(auth.session.version)}
                </span>
              )}
            </span>
          </a>
          {availableVersion && (
            <a
              className="panel-update-link"
              href={panelReleaseURL(availableVersion)}
              target="_blank"
              rel="noreferrer"
              title={t("sidebar.releaseNotes")}
            >
              {t("sidebar.updateAvailable", { version: availableVersion })}
            </a>
          )}
        </div>
        {onClose && (
          <Button
            iconOnly
            className="navigation-close"
            aria-label={t("dashboardLayout.closeNavigation")}
            onClick={onClose}
          >
            <NavigationIcon name="close" />
          </Button>
        )}
      </div>
      <nav className="navigation" aria-label={t("sidebar.mainNavigation")}>
        {navigation
          .filter(
            (item) =>
              routeRegistry[item.id].placement === "sidebar" &&
              canAccessPage(auth.session, item.id),
          )
          .map((item) => (
            <a
              key={item.id}
              href={`#${item.id}`}
              className="navigation-link"
              onClick={onNavigate}
              aria-current={page.id === item.id ? "page" : undefined}
            >
              <NavigationIcon name={item.icon} />
              <span>{item.label}</span>
            </a>
          ))}
        <PluginPageLinks
          pages={pages}
          current={page.id === "extension" ? page.path : undefined}
          onNavigate={onNavigate}
        />
      </nav>
      <AccountMenu />
    </aside>
  );
}
