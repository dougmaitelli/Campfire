import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { FileOperation } from "../../contracts/domains";
import { manageFiles, type FileResult } from "../../api/files";
import { Button } from "../forms/Button";
import { TextInput } from "../forms/TextInput";
import { NavigationIcon } from "../navigation/NavigationIcon";
import { InlineMessage } from "../status/InlineMessage";

interface SearchProps {
  serverID: string;
  directory: string;
  disabled: boolean;
  onReveal: (path: string) => void;
}

export function FileNameSearch(props: SearchProps) {
  const { t } = useTranslation();
  const id = useId();
  const [open, setOpen] = useState(false);
  const toggle = useRef<HTMLButtonElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const container = useRef<HTMLDivElement>(null);
  function show() {
    setOpen(true);
    input.current?.focus();
    input.current?.select();
  }
  function close() {
    setOpen(false);
    toggle.current?.focus();
  }
  useEffect(() => {
    if (open) input.current?.focus();
  }, [open]);
  useEffect(() => {
    function key(event: KeyboardEvent) {
      if (
        event.defaultPrevented ||
        event.altKey ||
        event.shiftKey ||
        document.querySelector('dialog[open], [aria-modal="true"]')
      )
        return;
      const target = event.target;
      const browser = container.current?.closest(".server-file-browser");
      if (!(target instanceof Element)) return;
      // Clicking the Files tab leaves focus on its link, not in the listing.
      // Page/background focus is also a valid starting point for Find.
      const control = target.closest(
        'a,button,input,textarea,select,[role="button"],[contenteditable="true"]',
      );
      const currentTab = browser
        ?.closest(".server-operations")
        ?.querySelector('.operations-tabs a[aria-current="page"]');
      if (control && !browser?.contains(control) && control !== currentTab)
        return;
      if (
        !container.current?.contains(target) &&
        target.closest('input,textarea,select,[contenteditable="true"]')
      )
        return;
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "f") {
        event.preventDefault();
        show();
      } else if (open && event.key === "Escape") {
        event.preventDefault();
        close();
      }
    }
    function outside(event: PointerEvent) {
      if (
        event.target instanceof Node &&
        !container.current?.contains(event.target)
      )
        setOpen(false);
    }
    window.addEventListener("keydown", key);
    if (open) document.addEventListener("pointerdown", outside);
    return () => {
      window.removeEventListener("keydown", key);
      document.removeEventListener("pointerdown", outside);
    };
  }, [open]);
  return (
    <div ref={container}>
      <Button
        ref={toggle}
        type="button"
        size="small"
        iconOnly
        aria-label={t("fileSearch.title")}
        title={t("fileSearch.title")}
        aria-keyshortcuts="Control+f Meta+f"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => (open ? close() : show())}
      >
        <NavigationIcon name="search" />
      </Button>
      {open && <SearchOverlay {...props} id={id} input={input} close={close} />}
    </div>
  );
}

function SearchOverlay({
  serverID,
  directory,
  disabled,
  onReveal,
  id,
  input,
  close,
}: SearchProps & {
  id: string;
  input: React.RefObject<HTMLInputElement | null>;
  close: () => void;
}) {
  const { t } = useTranslation();
  const [query, setQuery] = useState("");
  const [result, setResult] = useState<FileResult>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  function reset() {
    active.current?.abort();
    setLoading(false);
    setResult(undefined);
    setError("");
  }
  async function search() {
    reset();
    const controller = new AbortController();
    active.current = controller;
    setLoading(true);
    try {
      const next = await manageFiles(
        serverID,
        {
          operation: FileOperation.Search,
          path: directory,
          query: query.trim(),
        },
        controller.signal,
      );
      if (!controller.signal.aborted) setResult(next);
    } catch (cause) {
      if (!controller.signal.aborted)
        setError(
          cause instanceof Error ? cause.message : t("fileSearch.failed"),
        );
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }
  return (
    <div id={id} className="file-name-search">
      <form
        role="search"
        aria-label={t("fileSearch.title")}
        onSubmit={(e) => {
          e.preventDefault();
          if (!disabled && !loading && query.trim()) void search();
        }}
      >
        <TextInput
          ref={input}
          type="search"
          autoComplete="off"
          spellCheck={false}
          placeholder={t("fileSearch.title")}
          aria-label={t("fileSearch.label", { directory })}
          value={query}
          maxLength={255}
          onChange={(e) => {
            reset();
            setQuery(e.target.value);
          }}
        />
        <Button
          type="submit"
          size="small"
          disabled={disabled || loading || !query.trim()}
        >
          {t("common.search")}
        </Button>
        <Button
          type="button"
          size="small"
          iconOnly
          aria-label={t("serverTerminal.closeSearch")}
          onClick={close}
        >
          <NavigationIcon name="close" />
        </Button>
      </form>
      {error && <InlineMessage tone="warning">{error}</InlineMessage>}
      <div role="status">
        {loading
          ? t("fileSearch.searching")
          : result && (
              <>
                {t("fileSearch.matches", {
                  count: result.entries?.length ?? 0,
                })}
                {result.incomplete && <> {t("fileSearch.partial")}</>}
              </>
            )}
      </div>
      {result?.entries?.length ? (
        <ul>
          {result.entries.map((entry) => {
            const path = directory + entry.name;
            return (
              <li key={path}>
                <button
                  type="button"
                  className="file-breadcrumb"
                  disabled={disabled}
                  title={t("fileSearch.reveal")}
                  onClick={() => {
                    close();
                    onReveal(path);
                  }}
                >
                  {entry.name}
                </button>
              </li>
            );
          })}
        </ul>
      ) : null}
    </div>
  );
}
