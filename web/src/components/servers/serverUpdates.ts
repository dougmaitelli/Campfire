import type { RuntimeStatus } from "../../api/runtime";
import { serverNeedsEmberReview, type Server } from "../../api/servers";

export const updateLabels = {
  spark: "serverOperationsPage.sparkUpdateAvailable",
  ember: "emberUpdate.available",
  sync: "emberUpdate.syncRequired",
  game: "serverOperationsPage.gameUpdateAvailable",
  runtime: "serverOperationsPage.runtimeUpdateAvailable",
  restart: "emberUpdate.restartRequired",
} as const;

export type ServerUpdate = keyof typeof updateLabels;

export function serverUpdates(
  server: Server | undefined,
  status: RuntimeStatus | undefined,
  sparkUpdate = false,
) {
  const updates: ServerUpdate[] = [];
  if (sparkUpdate) updates.push("spark");
  if (serverNeedsEmberReview(server)) updates.push("ember");
  if (server?.deployment_sync_required) updates.push("sync");
  if (status?.game_update_available) updates.push("game");
  if (status?.runtime_update_available) updates.push("runtime");
  if (status?.restart_required) updates.push("restart");
  return updates;
}
