import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  listOfficialCatalog,
  previewEmberURL,
  type CatalogEntry,
  type Ember,
  type EmberPreview,
} from "../../api/embers";
import { BaseDialog } from "../layout/BaseDialog";
import { SearchField } from "../forms/SearchField";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";
import { Table, TableRow } from "../table/Table";
import { GameArt } from "../media/GameArt";
import "./ember-catalog.css";

export function EmberCatalogDialog({
  installed,
  onClose,
  onPreview,
}: {
  installed: Ember[];
  onClose: () => void;
  onPreview: (entry: CatalogEntry, preview: EmberPreview) => void;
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
  const imported = new Set(
    installed.map((e) => {
      if (e.update_url) return e.update_url;
      return e.origin?.update_url;
    }),
  );
  const available = (catalog?.entries ?? []).filter(
    (entry) => !imported.has(entry.update_url),
  );
  const rows = available
    .map((entry) => {
      const title = entry.slug
        .split("-")
        .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
        .join(" ");
      return { key: entry.slug, entry, title };
    })
    .filter(({ title, entry }) =>
      `${title} ${entry.slug}`
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
    );
  const selected = rows.find((r) => r.key === selection);
  async function confirm() {
    if (!selected || busy) return;
    const { entry } = selected;
    setBusy(true);
    setError("");
    try {
      const result = await previewEmberURL(entry.preview_url);
      if (result.format !== "ember" && !result.errors.length)
        throw new Error(t("emberCatalog.nativeOnly"));
      onPreview(entry, {
        ...result,
        ember: result.ember
          ? { ...result.ember, update_url: entry.update_url }
          : null,
      });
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
          <p role="status">
            {t(
              catalog.entries.length && !available.length
                ? "emberCatalog.allImported"
                : "emberCatalog.empty",
            )}
          </p>
        )}
        {rows.length > 0 && (
          <Table
            className="table-compact ember-catalog-table"
            aria-label={t("emberCatalog.description")}
          >
            <thead>
              <tr>
                <th colSpan={2} scope="colgroup">
                  {t("emberCatalog.game")}
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map(({ key, entry, title }) => (
                <TableRow
                  key={key}
                  onOpen={busy ? undefined : () => select(key)}
                  showCaret={false}
                >
                  <td className="table-fit">
                    <input
                      type="radio"
                      name="catalog-entry"
                      aria-label={title}
                      disabled={busy}
                      checked={selection === key}
                      onChange={() => select(key)}
                    />
                  </td>
                  <td>
                    <span className="ember-catalog-name">
                      <span className="ember-catalog-art" aria-hidden="true">
                        <GameArt
                          src={entry.art_url}
                          fallback={title.charAt(0)}
                        />
                      </span>
                      <strong>{title}</strong>
                    </span>
                  </td>
                </TableRow>
              ))}
            </tbody>
          </Table>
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
