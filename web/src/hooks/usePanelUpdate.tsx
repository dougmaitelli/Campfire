import {
  createContext,
  useContext,
  useEffect,
  useState,
  type ReactNode,
} from "react";
import { API_READ_TIMEOUT_MS } from "../api/client";
import {
  availablePanelVersion,
  PANEL_UPDATE_REFRESH_INTERVAL_MS,
} from "../api/panelUpdate";
import { PanelChangelog } from "../components/navigation/PanelChangelog";
import { canPerformPlatform } from "../permissions";
import { useAuthentication } from "./useAuthentication";

const PanelUpdateContext = createContext<string | undefined>(undefined);

export function PanelUpdateProvider({ children }: { children: ReactNode }) {
  const { session } = useAuthentication();
  const admin = canPerformPlatform(session, "administration");
  const [version, setVersion] = useState<string>();
  useEffect(() => {
    if (!admin) return;
    const controller = new AbortController();
    async function refresh() {
      // The notice is optional; a failed check must not interrupt the panel.
      const available = await availablePanelVersion(
        AbortSignal.any([
          controller.signal,
          AbortSignal.timeout(API_READ_TIMEOUT_MS),
        ]),
      ).catch(() => undefined);
      if (!controller.signal.aborted) setVersion(available);
    }
    void refresh();
    const timer = setInterval(
      () => void refresh(),
      PANEL_UPDATE_REFRESH_INTERVAL_MS,
    );
    return () => {
      clearInterval(timer);
      controller.abort();
    };
  }, [admin]);
  return (
    <PanelUpdateContext.Provider value={admin ? version : undefined}>
      {children}
      {admin && session?.version?.startsWith("v") && (
        <PanelChangelog key={session.version} version={session.version} />
      )}
    </PanelUpdateContext.Provider>
  );
}

export function usePanelUpdate() {
  return useContext(PanelUpdateContext);
}
