import { createContext, useContext } from "react";
import type { MonitoringSnapshot } from "../api/monitoring";
import { useMonitoring } from "./useMonitoring";

// null means a page owns the poll but has not received a sample yet.
export const EditorMonitoring = createContext<
  MonitoringSnapshot | null | undefined
>(undefined);

export function useEditorMonitoring(active: boolean) {
  const shared = useContext(EditorMonitoring);
  const local = useMonitoring(active && shared === undefined);
  if (!active) return null;
  return shared === undefined ? local.snapshot : shared;
}
