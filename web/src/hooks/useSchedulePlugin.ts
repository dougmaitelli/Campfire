import { useCallback, useState } from "react";
import type { PluginTarget, Schedule } from "../api/activity";
import {
  listScheduledPlugins,
  type PluginAction,
  type PluginActionOptions,
} from "../api/plugins";
import { useResourceDetails } from "./useResourceDetails";

export interface SchedulePluginSelection {
  options: PluginActionOptions[] | undefined;
  error: string | undefined;
  refresh: () => void;
  plugin: PluginActionOptions | undefined;
  action: PluginAction | undefined;
  stale: boolean;
  selectPlugin: (id: string) => void;
  selectAction: (id: string) => void;
  target: PluginTarget | undefined;
}

export function useSchedulePlugin(
  serverID: string,
  schedule: Schedule | null,
): SchedulePluginSelection {
  const load = useCallback(
    (signal: AbortSignal) => listScheduledPlugins(serverID, signal),
    [serverID],
  );
  const {
    data: options,
    error,
    refresh,
  } = useResourceDetails(serverID ? load : null);
  const [pluginID, setPluginID] = useState(schedule?.plugin_id);
  const [selection, setSelection] = useState({
    digest: schedule?.plugin_digest,
    id: schedule?.plugin_action,
  });
  const plugin = options?.find((item) => item.plugin_id === pluginID);
  // An upgrade can keep the same IDs while changing the code behind them.
  // Only an explicit choice may bind a saved schedule to a different package.
  const action =
    plugin && plugin.plugin_digest === selection.digest
      ? plugin.actions.find((item) => item.id === selection.id)
      : undefined;
  return {
    options,
    error,
    refresh,
    plugin,
    action,
    stale: !!selection.id && !action,
    selectPlugin(id: string) {
      setPluginID(id);
      setSelection({ digest: undefined, id: undefined });
    },
    selectAction(id: string) {
      setSelection({ id, digest: plugin?.plugin_digest });
    },
    target: plugin &&
      action && {
        plugin_id: plugin.plugin_id,
        plugin_action: action.id,
        plugin_digest: plugin.plugin_digest,
      },
  };
}
