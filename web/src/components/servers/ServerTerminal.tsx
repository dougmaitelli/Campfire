import { useCallback, useState, useRef, useId } from "react";
import { useTranslation } from "react-i18next";
import { sendConsole } from "../../api/runtime";
import { Button } from "../forms/Button";
import { History } from "lucide-react";
import { CommandHistory } from "./CommandHistory";
import { CommandSnippetInput } from "./CommandSnippetInput";
import { ConfirmDialog } from "../layout/ConfirmDialog";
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
  supportsCommands,
  canWrite,
}: {
  serverID: string;
  streamKey: string;
  streamMode: ConsoleStreamMode;
  onBusyChange: (busy: boolean) => void;
  supportsCommands: boolean;
  canWrite: boolean;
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
  const [error, setError] = useState<string | null>(null);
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
      {supportsCommands && (
        <CommandControls
          serverID={serverID}
          canWrite={canWrite}
          onBusyChange={onBusyChange}
          onError={setError}
          onSent={() => terminal.current?.scrollToBottom()}
        />
      )}
    </LogTerminal>
  );
}

function CommandControls({
  serverID,
  canWrite,
  onBusyChange,
  onError,
  onSent,
}: {
  serverID: string;
  canWrite: boolean;
  onBusyChange: (busy: boolean) => void;
  onError: (message: string | null) => void;
  onSent: () => void;
}) {
  const { t } = useTranslation();
  const [command, setCommand] = useState("");
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const history = useRef<string[]>([]);
  const historyIndex = useRef(0);
  const draft = useRef("");
  const inputID = useId();
  const [showHistory, setShowHistory] = useState(false);
  const [replacement, setReplacement] = useState<string | null>(null);
  function changeCommand(value: string) {
    setCommand(value);
    historyIndex.current = history.current.length;
    draft.current = value;
  }
  function insertHistoryCommand(value: string) {
    changeCommand(value);
    setShowHistory(false);
    setReplacement(null);
    requestAnimationFrame(() => document.getElementById(inputID)?.focus());
  }
  async function send() {
    if (pending.current || !canWrite || !command.trim()) return;
    pending.current = true;
    setBusy(true);
    onBusyChange(true);
    onError(null);
    try {
      await sendConsole(serverID, command);
      if (history.current.at(-1) !== command) history.current.push(command);
      history.current = history.current.slice(-100);
      historyIndex.current = history.current.length;
      draft.current = "";
      setCommand("");
      onSent();
    } catch (cause) {
      onError(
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
    <>
      <div className="server-terminal-controls">
        {canWrite && (
          <form
            id={`${inputID}-form`}
            className="server-terminal-command"
            onSubmit={(event) => {
              event.preventDefault();
              // Portaled snippet dialogs have their own forms; submitting one must never send.
              if (event.target === event.currentTarget) void send();
            }}
          >
            <CommandSnippetInput
              serverID={serverID}
              inputID={inputID}
              command={command}
              busy={busy}
              onChange={changeCommand}
              onError={onError}
              onRecall={(direction) => {
                if (historyIndex.current === history.current.length)
                  draft.current = command;
                historyIndex.current = Math.max(
                  0,
                  Math.min(
                    history.current.length,
                    historyIndex.current + direction,
                  ),
                );
                setCommand(
                  history.current[historyIndex.current] ?? draft.current,
                );
              }}
            />
          </form>
        )}
        <Button
          iconOnly
          type="button"
          title={t("serverTerminal.history")}
          aria-label={t("serverTerminal.history")}
          disabled={busy}
          onClick={() => setShowHistory(true)}
        >
          <History size={18} />
        </Button>
        {canWrite && (
          <Button
            type="submit"
            form={`${inputID}-form`}
            iconOnly
            variant="primary"
            disabled={busy || !command.trim()}
            loading={busy}
            aria-label={t("serverTerminal.sendCommand")}
            title={t("serverTerminal.sendCommand")}
          >
            <NavigationIcon name={busy ? "loading" : "send"} filled={!busy} />
          </Button>
        )}
      </div>
      {showHistory && (
        <CommandHistory
          serverID={serverID}
          onClose={() => setShowHistory(false)}
          onUse={
            canWrite
              ? (value) => {
                  if (command && command !== value) setReplacement(value);
                  else insertHistoryCommand(value);
                }
              : undefined
          }
        />
      )}
      {replacement !== null && canWrite && (
        <ConfirmDialog
          busy={false}
          title={t("serverTerminal.replaceDraft")}
          description={command}
          confirmLabel={t("serverTerminal.use")}
          error={null}
          onClose={() => setReplacement(null)}
          onConfirm={() => insertHistoryCommand(replacement)}
        />
      )}
    </>
  );
}
