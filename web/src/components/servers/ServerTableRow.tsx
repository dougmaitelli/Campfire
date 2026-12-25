import type { ReactNode } from "react";
import type { Server } from "../../api/servers";
import { ServerTab } from "../../contracts/domains";
import { canPerformServer } from "../../permissions";
import { GameArt } from "../media/GameArt";
import { TableRow } from "../table/Table";
import { GameStateReadings } from "./GameStateReadings";
import { ServerConfigurationNotices } from "./ServerConfigurationNotices";
import { ServerQuickControls } from "./ServerQuickControls";
import type { useServerTable } from "./useServerTable";
import "./server-table.css";

export function ServerTableRow({
  server,
  table,
  hasGameArt,
  openLabel,
  secondary,
  onError,
  children,
}: {
  server: Pick<Server, "id" | "name" | "spark_id">;
  table: ReturnType<typeof useServerTable>;
  hasGameArt: boolean;
  openLabel: string;
  secondary: ReactNode;
  onError: (message: string | null) => void;
  children: ReactNode;
}) {
  const inventory = table.inventoryByID.get(server.id);
  const monitored = table.monitoredByID.get(server.id);
  const status = table.runtime.statuses[server.id];
  function openConsole() {
    const href = table.links.server(server.id, ServerTab.Console);
    if (href) window.location.hash = href;
  }
  const gameReadings = monitored?.game && (
    <GameStateReadings
      game={monitored.game}
      now={table.now}
      usage={monitored.usage}
      elapsed={table.elapsed}
      runtimeState={status?.state}
      busy={status?.busy}
    />
  );
  return (
    <>
      <TableRow onOpen={openConsole}>
        {hasGameArt && (
          <td className="game-art-cell">
            <GameArt src={inventory?.ember_art_url} />
          </td>
        )}
        <td
          className={
            hasGameArt ? "table-primary game-art-name" : "table-primary"
          }
        >
          <button
            type="button"
            className="table-row-trigger"
            onClick={openConsole}
            aria-label={openLabel}
          >
            {server.name}
          </button>
          {secondary}
          <ServerConfigurationNotices server={inventory} status={status} />
        </td>
        {gameReadings && (
          <td className="game-state-inline-cell">{gameReadings}</td>
        )}
        {children}
        <td className="table-actions table-mobile-hidden">
          <ServerQuickControls
            id={server.id}
            name={server.name}
            status={status}
            canOperate={canPerformServer(inventory, "operate")}
            disabled={table.disabledSparks.has(server.spark_id)}
            onStatus={table.runtime.upsert}
            onError={onError}
          />
        </td>
      </TableRow>
      {gameReadings && (
        <TableRow
          className="server-game-state-row"
          onOpen={openConsole}
          showCaret={false}
        >
          <td colSpan={hasGameArt ? 7 : 6}>{gameReadings}</td>
        </TableRow>
      )}
    </>
  );
}
