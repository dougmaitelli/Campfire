import { useCallback, useState, useRef } from "react";
import { useTranslation } from "react-i18next";
import { sendConsole } from "../../api/runtime";
import { Button } from "../forms/Button";
import { TextInput } from "../forms/TextInput";
import { NavigationIcon } from "../navigation/NavigationIcon";
import { InlineMessage } from "../status/InlineMessage";
import { StatusPill, type StatusTone } from "../status/StatusPill";
import {
  LogTerminal,
  type LogTerminalHandle,
  type LogWriter,
} from "../terminal/LogTerminal";
import { connectConsole, type ConsoleStreamMode } from "./consoleStream";

export function ServerTerminal({
  serverID,
  streamKey,
  streamMode,
  onBusyChange,
  canWrite = true,
}: {
  serverID: string;
  streamKey: string;
  streamMode: ConsoleStreamMode;
  onBusyChange: (busy: boolean) => void;
  canWrite?: boolean;
}) {
  const { t } = useTranslation();
  const terminal = useRef<LogTerminalHandle>(null);
  const [connection, setConnection] = useState<{
    label: string;
    tone: StatusTone;
  }>({ label: t("serverTerminal.connecting"), tone: "pending" });
  const source = useCallback(
    (onOutput: LogWriter) =>
      connectConsole({
        url: `/api/v1/servers/${encodeURIComponent(serverID)}/console/stream`,
        mode: streamMode,
        onConnection: setConnection,
        onOutput,
      }),
    [serverID, streamMode],
  );
  const [command, setCommand] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pending = useRef(false);
  const history = useRef<string[]>([]);
  const historyIndex = useRef(0);
  const draft = useRef("");
  async function send() {
    if (pending.current || !canWrite || !command.trim()) return;
    pending.current = true;
    setBusy(true);
    onBusyChange(true);
    setError(null);
    try {
      await sendConsole(serverID, command);
      if (history.current.at(-1) !== command) history.current.push(command);
      history.current = history.current.slice(-100);
      historyIndex.current = history.current.length;
      draft.current = "";
      setCommand("");
      terminal.current?.scrollToBottom();
    } catch (cause) {
      setError(
        cause instanceof Error
          ? cause.message
          : t("serverTerminal.unableToSendCommand"),
      );
    } finally {
      pending.current = false;
      setBusy(false);
      onBusyChange(false);
    }
  }
  return (
    <LogTerminal
      key={serverID}
      ref={terminal}
      className="console-panel"
      source={source}
      sourceKey={streamKey}
      downloadPrefix={`console-${serverID}`}
      label={t("serverTerminal.consoleOutput")}
      searchLabel={t("serverTerminal.search")}
      status={
        <span role="status">
          <StatusPill tone={connection.tone}>{connection.label}</StatusPill>
        </span>
      }
      notice={error && <InlineMessage role="alert">{error}</InlineMessage>}
    >
      {canWrite && (
        <form
          className="server-terminal-command"
          onSubmit={(event) => {
            event.preventDefault();
            void send();
          }}
        >
          <div className="server-terminal-input">
            <span aria-hidden="true">{">"}</span>
            <TextInput
              aria-label={t("serverTerminal.command")}
              value={command}
              readOnly={busy}
              maxLength={4096}
              placeholder={t(
                busy
                  ? "serverTerminal.sending"
                  : "serverTerminal.sendCommandPlaceholder",
              )}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              onChange={(event) => {
                setCommand(event.target.value);
                historyIndex.current = history.current.length;
                draft.current = event.target.value;
              }}
              onKeyDown={(event) => {
                if (
                  busy ||
                  (event.key !== "ArrowUp" && event.key !== "ArrowDown")
                )
                  return;
                event.preventDefault();
                if (historyIndex.current === history.current.length)
                  draft.current = command;
                historyIndex.current = Math.max(
                  0,
                  Math.min(
                    history.current.length,
                    historyIndex.current + (event.key === "ArrowUp" ? -1 : 1),
                  ),
                );
                setCommand(
                  history.current[historyIndex.current] ?? draft.current,
                );
              }}
            />
          </div>
          <Button
            type="submit"
            iconOnly
            variant="primary"
            disabled={busy || !command.trim()}
            loading={busy}
            aria-label={t("serverTerminal.sendCommand")}
            title={t("serverTerminal.sendCommand")}
          >
            <NavigationIcon name={busy ? "loading" : "send"} filled={!busy} />
          </Button>
        </form>
      )}
    </LogTerminal>
  );
}
