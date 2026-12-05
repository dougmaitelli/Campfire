import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  listOfficialCatalog,
  previewEmberURL,
  type CatalogEntry,
  type Ember,
  type EmberPreview,
  type EmberUpdate,
} from "../../api/embers";
import { BaseDialog } from "../layout/BaseDialog";
import { SearchField } from "../forms/SearchField";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";
import { GameArt } from "../media/GameArt";
import "./ember-catalog.css";

export function EmberCatalogDialog({
  installed,
  updates,
  onClose,
  onPreview,
}: {
  installed: Ember[];
  updates: EmberUpdate[];
  onClose: () => void;
  onPreview: (
    entry: CatalogEntry,
    preview: EmberPreview,
    local: Ember | null,
  ) => void;
}) {
  const { t } = useTranslation();
  const [catalog, setCatalog] = useState<Awaited<
    ReturnType<typeof listOfficialCatalog>
  > | null>(null);
  const [error, setError] = useState("");
  const [attempt, retry] = useState(0);
  const [busy, setBusy] = useState(false);
  const [query, search] = useState("");
  const [selection, select] = useState<string | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    void listOfficialCatalog(controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) setCatalog(data);
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted)
          setError(
            cause instanceof Error ? cause.message : t("emberCatalog.invalid"),
          );
      });
    return () => controller.abort();
  }, [attempt, t]);
  const rows = (catalog?.entries ?? [])
    .flatMap((entry) => {
      const locals = installed.filter(
        (e) => (e.updateUrl ?? e.origin?.update_url) === entry.update_url,
      );
      const title = entry.slug
        .split("-")
        .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
        .join(" ");
      return (locals.length ? locals : [null]).map((local) => ({
        key: `${entry.slug}/${local?.id ?? ""}`,
        entry,
        local,
        title,
      }));
    })
    .filter(({ title, entry, local }) =>
      `${title} ${entry.slug} ${local?.name ?? ""}`
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
    );
  const selected = rows.find((r) => r.key === selection);
  async function confirm() {
    if (!selected || busy) return;
    const { entry, local } = selected;
    setBusy(true);
    setError("");
    try {
      const result = await previewEmberURL(entry.preview_url);
      if (result.format !== "ember" && !result.errors.length)
        throw new Error(t("emberCatalog.nativeOnly"));
      onPreview(
        entry,
        {
          ...result,
          ember: result.ember
            ? { ...result.ember, updateUrl: entry.update_url }
            : null,
        },
        local,
      );
    } catch (cause) {
      setError(
        cause instanceof Error ? cause.message : t("emberCatalog.invalid"),
      );
    } finally {
      setBusy(false);
    }
  }
  return (
    <BaseDialog
      className="confirm-dialog ember-catalog-dialog"
      heading={t("emberCatalog.title")}
      busy={busy}
      onClose={onClose}
      initialFocus="input[type=search]"
    >
      <SearchField
        label={t("emberCatalog.search")}
        value={query}
        disabled={busy}
        onChange={(e) => {
          search(e.target.value);
          select(null);
        }}
      />
      <div className="ember-catalog-results">
        {error && (
          <InlineMessage role="alert">
            {error}{" "}
            {!catalog && (
              <Button
                onClick={() => {
                  setError("");
                  retry((n) => n + 1);
                }}
              >
                {t("common.retry")}
              </Button>
            )}
          </InlineMessage>
        )}
        {!catalog && !error && <p role="status">{t("common.loading")}</p>}
        {catalog && !rows.length && (
          <p role="status">{t("emberCatalog.empty")}</p>
        )}
        {rows.length > 0 && (
          <fieldset className="ember-catalog-list" disabled={busy}>
            <legend className="visually-hidden">
              {t("emberCatalog.description")}
            </legend>
            {rows.map(({ key, entry, local, title }) => (
              <label key={key} className="ember-catalog-row">
                <span className="ember-catalog-art" aria-hidden="true">
                  <span>{title.charAt(0)}</span>
                  <GameArt src={entry.art_url} />
                </span>
                <span className="ember-catalog-name">
                  <strong>{title}</strong>
                  {local && (
                    <small>
                      {t(
                        updates.some(
                          (u) =>
                            u.ember_id === local.id && u.available && !u.error,
                        )
                          ? "emberCatalog.reviewUpdate"
                          : "emberCatalog.reviewInstalled",
                        { name: local.name },
                      )}
                    </small>
                  )}
                </span>
                <input
                  type="radio"
                  name="catalog-entry"
                  checked={selection === key}
                  onChange={() => select(key)}
                />
              </label>
            ))}
          </fieldset>
        )}
      </div>
      <footer className="ember-catalog-footer">
        <Button disabled={busy} onClick={onClose}>
          {t("common.cancel")}
        </Button>
        <Button
          variant="primary"
          disabled={!selected || busy}
          loading={busy}
          onClick={() => void confirm()}
        >
          {t("emberCatalog.preview")}
        </Button>
      </footer>
    </BaseDialog>
  );
}
