import i18n from "../../i18n";
import { useTranslation } from "react-i18next";
import { ActionGroup } from "../layout/ActionGroup";
import { Button } from "../forms/Button";
import { TextInput } from "../forms/TextInput";
import { NavigationIcon } from "../navigation/NavigationIcon";
import {
  useEffect,
  useImperativeHandle,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import {
  SearchAddon,
  type ISearchOptions,
  type ISearchResultChangeEvent,
} from "@xterm/addon-search";
import "@xterm/xterm/css/xterm.css";
import "./log-terminal.css";

const searchResultLimit = 1000;

export type LogWriter = (content: string, replace?: boolean) => void;
export interface LogTerminalHandle {
  scrollToBottom(): void;
}

// The viewer only consumes output. Transports, status and command entry belong to callers.
export function LogTerminal({
  source,
  sourceKey,
  downloadPrefix,
  downloadTitle,
  label,
  searchLabel,
  status,
  children,
  notice,
  className,
  ref,
}: {
  source: (write: LogWriter) => void | (() => void);
  sourceKey?: string;
  downloadPrefix: string;
  downloadTitle?: string;
  label: string;
  searchLabel: string;
  status?: ReactNode;
  children?: ReactNode;
  notice?: ReactNode;
  className?: string;
  ref?: Ref<LogTerminalHandle>;
}) {
  const { t } = useTranslation();
  const container = useRef<HTMLDivElement>(null);
  const terminal = useRef<Terminal | null>(null);
  const search = useRef<SearchAddon | null>(null);
  const searchDecorations = useRef<ISearchOptions["decorations"]>(undefined);
  const searchInput = useRef<HTMLInputElement>(null);
  const [searchOpen, setSearchOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [noResults, setNoResults] = useState(false);
  const [results, setResults] = useState<ISearchResultChangeEvent>({
    resultIndex: -1,
    resultCount: 0,
  });
  const countValues = {
    current:
      results.resultIndex < 0
        ? "–"
        : (results.resultIndex + 1).toLocaleString(),
    total:
      results.resultCount.toLocaleString() +
      (results.resultCount >= searchResultLimit ? "+" : ""),
  };

  function find(previous = false, incremental = false, value = query) {
    const addon = search.current;
    const decorations = searchDecorations.current;
    if (!addon || !decorations) return;
    if (!value) {
      addon.clearDecorations();
      terminal.current?.clearSelection();
      setNoResults(false);
      setResults({ resultIndex: -1, resultCount: 0 });
      return;
    }
    const options = { incremental, decorations };
    const found = previous
      ? addon.findPrevious(value, options)
      : addon.findNext(value, options);
    setNoResults(!found);
  }

  function openSearch() {
    setSearchOpen(true);
    find(false, true);
    searchInput.current?.focus();
    searchInput.current?.select();
  }

  function closeSearch() {
    setSearchOpen(false);
    search.current?.clearDecorations();
    setResults({ resultIndex: -1, resultCount: 0 });
    terminal.current?.clearSelection();
    terminal.current?.focus();
  }

  useEffect(() => {
    if (searchOpen) searchInput.current?.focus();
  }, [searchOpen]);
  useImperativeHandle(
    ref,
    () => ({ scrollToBottom: () => terminal.current?.scrollToBottom() }),
    [],
  );
  function downloadLogs() {
    const buffer = terminal.current?.buffer.active;
    if (!buffer) return;
    let content = "";
    for (let index = 0; index < buffer.length; index++) {
      const line = buffer.getLine(index);
      if (!line) continue;
      if (index > 0 && !line.isWrapped) content += "\n";
      content += line.translateToString(true);
    }
    const url = URL.createObjectURL(
      new Blob([content.trimEnd() + "\n"], {
        type: "text/plain;charset=utf-8",
      }),
    );
    const link = document.createElement("a");
    link.href = url;
    link.download = `${downloadPrefix}-${new Date().toISOString().replace(/[:.]/g, "-")}.log`;
    document.body.append(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  useEffect(() => {
    if (!container.current) return;
    const colors = getComputedStyle(document.documentElement);
    searchDecorations.current = {
      matchBackground: colors.getPropertyValue("--accent-subtle").trim(),
      matchOverviewRuler: colors.getPropertyValue("--accent").trim(),
      activeMatchBackground: colors.getPropertyValue("--accent-border").trim(),
      activeMatchBorder: colors.getPropertyValue("--accent").trim(),
      activeMatchColorOverviewRuler: colors.getPropertyValue("--accent").trim(),
    };
    const term = new Terminal({
      allowProposedApi: true,
      disableStdin: true,
      convertEol: true,
      cursorBlink: false,
      cursorInactiveStyle: "none",
      fontSize: 14,
      lineHeight: 1.5,
      fontFamily: i18n.t(
        "serverTerminal.uiMonospaceSFMonoRegularMenloConsolasMonospace",
      ),
      scrollback: 5000,
      screenReaderMode: true,
      theme: {
        background: colors.getPropertyValue("--console-bg").trim(),
        foreground: colors.getPropertyValue("--text").trim(),
        selectionBackground: colors
          .getPropertyValue("--console-selection")
          .trim(),
        black: colors.getPropertyValue("--surface-hover").trim(),
        red: colors.getPropertyValue("--danger").trim(),
        green: colors.getPropertyValue("--success").trim(),
        yellow: colors.getPropertyValue("--warning").trim(),
        blue: "#7ab7ed",
        magenta: "#c49be8",
        cyan: "#80d4ce",
        white: colors.getPropertyValue("--text").trim(),
        brightBlack: colors.getPropertyValue("--muted").trim(),
        brightRed: "#fca5a5",
        brightGreen: "#a7dfab",
        brightYellow: "#f4da92",
        brightBlue: "#a4cff4",
        brightMagenta: "#d9b9f1",
        brightCyan: "#a4e5e0",
        brightWhite: "#ffffff",
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    const searchAddon = new SearchAddon({ highlightLimit: searchResultLimit });
    term.loadAddon(searchAddon);
    const resultListener = searchAddon.onDidChangeResults((next) => {
      setResults(next);
      setNoResults(next.resultCount === 0);
    });
    search.current = searchAddon;
    term.open(container.current);
    terminal.current = term;
    let frame = 0;
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => fit.fit());
    });
    observer.observe(container.current);
    fit.fit();
    return () => {
      observer.disconnect();
      cancelAnimationFrame(frame);
      resultListener.dispose();
      terminal.current = null;
      search.current = null;
      term.dispose();
    };
  }, []);
  useEffect(() => {
    const term = terminal.current;
    if (!term) return;
    return source((content, replace) =>
      term.write(`${replace ? "\x1b[H\x1b[2J\x1b[3J" : ""}${content}`),
    );
  }, [source, sourceKey]);
  return (
    <div
      className={["server-terminal", className].filter(Boolean).join(" ")}
      onKeyDownCapture={(event) => {
        if (
          (event.ctrlKey || event.metaKey) &&
          event.key.toLowerCase() === "f"
        ) {
          event.preventDefault();
          event.stopPropagation();
          openSearch();
        } else if (searchOpen && event.key === "Escape") {
          event.preventDefault();
          event.stopPropagation();
          closeSearch();
        }
      }}
    >
      <div className="server-terminal-window">
        <div className="server-terminal-toolbar">
          <Button
            className="server-terminal-search-toggle"
            size="small"
            type="button"
            iconOnly
            aria-label={searchLabel}
            aria-expanded={searchOpen}
            title={searchLabel}
            onClick={openSearch}
          >
            <NavigationIcon name="search" />
          </Button>
          {searchOpen && (
            <form
              className="server-terminal-search"
              role="search"
              aria-label={searchLabel}
              onSubmit={(event) => {
                event.preventDefault();
                find();
              }}
            >
              <TextInput
                ref={searchInput}
                aria-label={searchLabel}
                placeholder={searchLabel}
                value={query}
                autoComplete="off"
                spellCheck={false}
                onChange={(event) => {
                  setQuery(event.target.value);
                  find(false, true, event.target.value);
                }}
                onKeyDown={(event) => {
                  if (event.key === "Enter") {
                    event.preventDefault();
                    find(event.shiftKey);
                  }
                }}
              />
              <Button
                size="small"
                type="button"
                disabled={!query}
                onClick={() => find(true)}
              >
                {t("serverTerminal.previous")}
              </Button>
              <Button size="small" type="submit" disabled={!query}>
                {t("serverTerminal.next")}
              </Button>
              <Button
                size="small"
                type="button"
                iconOnly
                aria-label={t("serverTerminal.closeSearch")}
                onClick={closeSearch}
              >
                <NavigationIcon name="close" />
              </Button>
              <span className="server-terminal-search-status">
                <span
                  aria-hidden="true"
                  data-label={t("serverTerminal.noResults")}
                />
                <span
                  role="status"
                  aria-label={
                    noResults
                      ? t("serverTerminal.noResults")
                      : results.resultCount > 0
                        ? t("serverTerminal.matchCountLabel", countValues)
                        : undefined
                  }
                >
                  {noResults
                    ? t("serverTerminal.noResults")
                    : results.resultCount > 0
                      ? t("serverTerminal.matchCount", countValues)
                      : ""}
                </span>
              </span>
            </form>
          )}
          {status}
          <ActionGroup>
            <Button
              size="small"
              type="button"
              iconOnly
              aria-label={t("serverTerminal.downloadLogs")}
              title={
                downloadTitle ??
                t("serverTerminal.downloadRetainedConsoleOutputUpTo5000LinesOf")
              }
              onClick={downloadLogs}
            >
              <NavigationIcon name="download" />
            </Button>
          </ActionGroup>
        </div>
        <div
          className="server-terminal-screen"
          role="region"
          aria-label={label}
        >
          <div ref={container} className="server-terminal-content" />
        </div>
        {children}
      </div>
      {notice}
    </div>
  );
}
