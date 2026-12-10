import type { ComponentProps, ReactNode } from "react";
import { TableRow } from "../table/Table";
import "./server-table.css";

export function ServerTableRow({
  art,
  identity,
  gameReadings,
  columnCount,
  onOpen,
  children,
  ...props
}: ComponentProps<typeof TableRow> & {
  art?: ReactNode;
  identity: ReactNode;
  gameReadings?: ReactNode;
  columnCount: number;
}) {
  return (
    <>
      <TableRow {...props} onOpen={onOpen}>
        {art && <td className="game-art-cell">{art}</td>}
        <td className={art ? "table-primary game-art-name" : "table-primary"}>
          {identity}
        </td>
        {gameReadings && (
          <td className="game-state-inline-cell">{gameReadings}</td>
        )}
        {children}
      </TableRow>
      {gameReadings && (
        <TableRow
          className="server-game-state-row"
          onOpen={onOpen}
          showCaret={false}
        >
          <td colSpan={columnCount}>{gameReadings}</td>
        </TableRow>
      )}
    </>
  );
}
