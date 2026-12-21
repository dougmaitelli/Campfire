import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { API_READ_TIMEOUT_MS } from "../api/client";
import { listPluginPages, type PluginPage } from "../api/pluginPages";
import { useAuthentication } from "./useAuthentication";

const refreshInterval = 30000;
const empty: PluginPage[] = [];
const SidebarPages = createContext<PluginPage[] | null>(empty);

export function SidebarPluginPagesProvider({
  managing,
  children,
}: {
  managing: boolean;
  children: ReactNode;
}) {
  // Invalidate before rendering the next destination: management may have
  // disabled or replaced the page the user is navigating to.
  const [visit, setVisit] = useState({ managing, version: 0 });
  if (visit.managing !== managing)
    setVisit({
      managing,
      version: managing ? visit.version : visit.version + 1,
    });
  const pages = usePluginPages(undefined, visit.version);
  return (
    <SidebarPages.Provider value={pages}>{children}</SidebarPages.Provider>
  );
}

export function useSidebarPluginPages() {
  return useContext(SidebarPages);
}

export function useServerPluginPages(serverID: string | null) {
  return usePluginPages(serverID, 0);
}

// undefined selects the sidebar; null disables discovery until server.view.
function usePluginPages(serverID: string | undefined | null, version: number) {
  const { session } = useAuthentication();
  const user =
    session?.authenticated && !session.view_as ? session.user_id : null;
  const request = useMemo(
    () =>
      user === null || serverID === null ? null : { user, serverID, version },
    [user, serverID, version],
  );
  const [result, setResult] = useState<{
    request: typeof request;
    pages: PluginPage[];
  }>();
  useEffect(() => {
    if (!request) return;
    const { serverID } = request;
    const location = serverID === undefined ? "sidebar" : "server";
    const controller = new AbortController();
    let timer: number | undefined;
    let pending = false;
    async function refresh() {
      if (pending || document.hidden) return;
      clearTimeout(timer);
      pending = true;
      const pages = await listPluginPages(
        serverID,
        AbortSignal.any([
          controller.signal,
          AbortSignal.timeout(API_READ_TIMEOUT_MS),
        ]),
      ).catch(() => empty);
      if (controller.signal.aborted) return;
      pending = false;
      const visible = pages.every((page) => page.location === location)
        ? pages
        : empty;
      setResult((previous) =>
        previous?.request === request && samePages(previous.pages, visible)
          ? previous
          : { request, pages: visible },
      );
      timer = window.setTimeout(load, refreshInterval);
    }
    function load() {
      void refresh();
    }
    load();
    window.addEventListener("focus", load);
    document.addEventListener("visibilitychange", load);
    return () => {
      controller.abort();
      clearTimeout(timer);
      window.removeEventListener("focus", load);
      document.removeEventListener("visibilitychange", load);
    };
  }, [request]);
  if (!request) return empty;
  return result?.request === request ? result.pages : null;
}

// Keep the mounted page stable across unchanged background reads.
function samePages(previous: PluginPage[], next: PluginPage[]) {
  return (
    previous.length === next.length &&
    previous.every((page, index) => {
      const other = next[index]!;
      return (
        page.plugin_id === other.plugin_id &&
        page.plugin_name === other.plugin_name &&
        page.id === other.id &&
        page.name === other.name &&
        page.revision === other.revision
      );
    })
  );
}
