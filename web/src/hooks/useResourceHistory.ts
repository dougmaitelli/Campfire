import { readResourceHistory } from "../api/resourceHistory";
import { useServerHistory } from "./useServerHistory";

const readLastHour = (id: string, signal: AbortSignal) =>
  readResourceHistory(id, 1, signal);
export function useResourceHistory(serverID: string | undefined) {
  return useServerHistory(serverID, readLastHour, 30_000);
}
