import { DevicePushProvider } from "./hooks/useDevicePush";
import { PanelUpdateProvider } from "./hooks/usePanelUpdate";
import { SidebarPluginPagesProvider } from "./hooks/usePluginPages";
import { SidebarPluginRoute } from "./routing/PluginPageRoute";
import { lazy, Suspense } from "react";
import { useTranslation } from "react-i18next";
import { RoleCatalogProvider } from "./hooks/useRoleCatalog";
import { ResourceInspectionProvider } from "./routing/ResourceInspection";
import { canAccessPage, routeRegistry } from "./routing/routeRegistry";
import { DashboardLayout } from "./components/layout/DashboardLayout";
import { EmptyPage } from "./pages/EmptyPage";
import { ContentState } from "./components/layout/ContentState";
import { NotificationsProvider } from "./hooks/useNotifications";
import { useCurrentPage } from "./routing/useCurrentPage";
import { AuthenticationPage } from "./pages/AuthenticationPage";
import {
  AuthenticationProvider,
  useAuthentication,
} from "./hooks/useAuthentication";
import { ConnectionStatusProvider } from "./components/status/ConnectionStatus";

const PublicStatusPage = lazy(() =>
  import("./pages/PublicStatusPage").then((m) => ({
    default: m.PublicStatusPage,
  })),
);

export function App() {
  const { t } = useTranslation();
  const path = window.location.pathname;
  if (path === "/status" || path.startsWith("/status/")) {
    const match = /^\/status\/([a-z0-9][a-z0-9-]{1,62}[a-z0-9])\/?$/.exec(path);
    return (
      <Suspense
        fallback={
          <main className="public-status">
            <p>{t("common.loading")}</p>
          </main>
        }
      >
        <PublicStatusPage key={path} slug={match?.[1] ?? null} />
      </Suspense>
    );
  }
  return (
    <AuthenticationProvider>
      <AuthenticationGate />
    </AuthenticationProvider>
  );
}

function AuthenticationGate() {
  useTranslation();
  const auth = useAuthentication();
  return auth.session?.authenticated ? (
    <ConnectionStatusProvider key={auth.session.user_id}>
      <DevicePushProvider
        user={auth.session.view_as ? null : auth.session.user_id}
      >
        <PanelUpdateProvider>
          <ManagementApp />
        </PanelUpdateProvider>
      </DevicePushProvider>
    </ConnectionStatusProvider>
  ) : (
    <AuthenticationPage />
  );
}

function ManagementApp() {
  const { t } = useTranslation();
  const page = useCurrentPage();
  const auth = useAuthentication();
  let content;
  let roleCatalog = false;
  if (page.id === "extension") {
    content = <SidebarPluginRoute path={page.path} />;
  } else if (!canAccessPage(auth.session, page.id)) {
    content = <EmptyPage title={t("app.youDoNotHaveAccessToThisPage")} />;
  } else {
    roleCatalog = page.id === "users" || page.id === "roles";
    const { Page } = routeRegistry[page.id];
    content = (
      <Suspense fallback={<ContentState loading resource={page.label} />}>
        <Page />
      </Suspense>
    );
  }

  const workspace = (
    <ResourceInspectionProvider key={page.id}>
      <DashboardLayout page={page}>{content}</DashboardLayout>
    </ResourceInspectionProvider>
  );
  return (
    <NotificationsProvider key={auth.session?.user_id}>
      <SidebarPluginPagesProvider managing={page.id === "plugins"}>
        {roleCatalog ? (
          <RoleCatalogProvider
            key={page.id}
            withPermissions={page.id === "roles"}
          >
            {workspace}
          </RoleCatalogProvider>
        ) : (
          workspace
        )}
      </SidebarPluginPagesProvider>
    </NotificationsProvider>
  );
}
