import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { LogTerminal, type LogWriter } from "../terminal/LogTerminal";
import { connectConsole } from "../servers/consoleStream";
import { StatusPill, type StatusTone } from "../status/StatusPill";

export function SparkLogTerminal({ id }: { id: string }) {
  const { t } = useTranslation();
  const [connection, setConnection] = useState<{
    label: string;
    tone: StatusTone;
  }>({ label: t("consoleStream.connecting"), tone: "pending" });
  const source = useCallback(
    (write: LogWriter) =>
      connectConsole({
        url: `/api/v1/sparks/${encodeURIComponent(id)}/logs/stream`,
        mode: "live",
        preserveTimestamps: true,
        onConnection: setConnection,
        onOutput: (content, replace) =>
          write(
            content
              .split("\n")
              .map((line) => line.replace(/\p{Cc}/gu, " "))
              .join("\n"),
            replace,
          ),
      }),
    [id],
  );
  return (
    <LogTerminal
      source={source}
      label={t("fleet.logs")}
      searchLabel={t("fleet.searchLogs")}
      downloadPrefix={`spark-${id}`}
      downloadTitle={t("serverTerminal.downloadLogs")}
      status={
        <span role="status">
          <StatusPill tone={connection.tone}>{connection.label}</StatusPill>
        </span>
      }
    />
  );
}
