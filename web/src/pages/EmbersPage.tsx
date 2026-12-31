import i18n from "../i18n";
import { useTranslation, Trans } from "react-i18next";
import { ContentPanel } from "../components/layout/ContentPanel";
import { Button } from "../components/forms/Button";
import { ActionGroup } from "../components/layout/ActionGroup";
import { ListToolbar } from "../components/layout/ListToolbar";
import { InlineMessage } from "../components/status/InlineMessage";
import { PageHeader } from "../components/layout/PageHeader";
import { useMemo, useState } from "react";
import {
  listEmbers,
  listEmberUpdates,
  checkEmberUpdate,
  downloadEmberUpdate,
  type Ember,
  type EmberPreview,
} from "../api/embers";
import { useCollection } from "../hooks/useCollection";
import { EmberCatalogDialog } from "../components/embers/EmberCatalogDialog";
import { ImportEmberDrawer } from "../drawers/ImportEmberDrawer";

import { Table, TableRow } from "../components/table/Table";
import { UpdateStatus } from "../components/status/UpdateStatus";
import { PortPill } from "../components/network/PortPill";
import { GameArt } from "../components/media/GameArt";
import { EMPTY_VALUE } from "../utils/formatDisplayValue";
import { useResourceSelection } from "../routing/useResourceSelection";
import "./embers.css";

export function EmbersPage() {
  const { t } = useTranslation();
  const { items, loading, error, canConfirmMissing, refresh, upsert } =
    useCollection(listEmbers);
  const hasGameArt = items.some((ember) => ember.art_url);
  const [importing, setImporting] = useState(false);
  const [catalogOpen, setCatalogOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const { selected: editing, select: setEditing } = useResourceSelection(
    items,
    canConfirmMissing,
  );
  const checks = useCollection(listEmberUpdates);
  const updates = useMemo(
    () => new Map(checks.items.map((status) => [status.ember_id, status])),
    [checks.items],
  );
  function canUpdate(ember: Ember) {
    const status = updates.get(ember.id);
    return (
      !!(ember.update_url ?? ember.origin?.update_url) &&
      !!status?.available &&
      !status.error
    );
  }
  const hasUpdates = items.some(canUpdate);
  const stackUpdates =
    hasUpdates || items.some((ember) => updates.get(ember.id)?.error);
  const [busy, setBusy] = useState<string | null>(null);
  const [checking, setChecking] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [update, setUpdate] = useState<{
    preview: EmberPreview;
    url: string;
  } | null>(null);
  const refreshChecks = checks.refresh;
  async function checkAll() {
    if (busy || checking) return;
    setChecking(true);
    setActionError(null);
    const failed: string[] = [];
    try {
      for (const ember of items) {
        if (!(ember.update_url ?? ember.origin?.update_url)) continue;
        try {
          checks.upsert(await checkEmberUpdate(ember.id));
        } catch {
          failed.push(ember.name);
        }
      }
      if (failed.length > 0) {
        setActionError(
          i18n.t("embersPage.unableToCheckUpdatesFor", {
            failedJoin: failed.join(", "),
          }),
        );
      }
    } finally {
      setChecking(false);
    }
  }
  async function download(ember: Ember) {
    if (busy || checking) return;
    setBusy(ember.id);
    setActionError(null);
    try {
      const preview = await downloadEmberUpdate(ember.id);
      setEditing(ember);
      setUpdate({
        preview,
        url: ember.update_url ?? ember.origin?.update_url ?? "",
      });
      setImporting(true);
      await refreshChecks();
    } catch (cause) {
      setActionError(
        cause instanceof Error
          ? cause.message
          : i18n.t("embersPage.unableToDownloadUpdate"),
      );
    } finally {
      setBusy(null);
    }
  }
  return (
    <section aria-labelledby="page-title">
      <PageHeader
        title={t("common.embers")}
        description={t("embersPage.gameDefinitionsUsedToConfigureYourServers")}
        primaryAction={{
          label: t("embersPage.createEmber"),
          compactLabel: t("common.createAction"),
          onClick: () => {
            setCreating(true);
            setImporting(true);
          },
        }}
        secondaryActions={[
          {
            label: t("emberCatalog.title"),
            icon: "search",
            disabled: loading || !!error,
            onSelect: () => setCatalogOpen(true),
          },
          {
            label: t("embersPage.importEmber"),
            icon: "upload",
            onSelect: () => {
              setCreating(false);
              setImporting(true);
            },
          },
        ]}
      />
      <ListToolbar>
        <Button
          disabled={
            loading ||
            checking ||
            busy !== null ||
            !items.some((ember) => ember.update_url ?? ember.origin?.update_url)
          }
          onClick={() => {
            void checkAll();
          }}
          loading={checking}
          loadingLabel={t("embersPage.checkingUpdates")}
        >
          {t("embersPage.checkUpdates")}
        </Button>
        <span className="field-help">
          {t(
            "embersPage.updatesAreCheckedDailyReviewUpdatesBeforeReplacingTheLocal",
          )}
        </span>
      </ListToolbar>
      {error && items.length > 0 && (
        <InlineMessage role="alert">{error}</InlineMessage>
      )}
      {(actionError ?? checks.error) && (
        <InlineMessage role="alert">
          {actionError ?? checks.error}
        </InlineMessage>
      )}
      <ContentPanel aria-busy={loading}>
        <Table
          className={stackUpdates ? "embers-table table-stacked" : undefined}
          empty={items.length === 0}
          loading={loading}
          error={error}
          resource={t("common.embers")}
          emptyDescription={t(
            "embersPage.importAGameDefinitionBeforeCreatingServers",
          )}
          emptyAction={
            <Button variant="primary" onClick={() => setImporting(true)}>
              {t("embersPage.importEmber2")}
            </Button>
          }
          onRetry={() => {
            void refresh();
          }}
        >
          <caption className="visually-hidden">
            {t("embersPage.importedEmbers")}
          </caption>
          <thead>
            <tr>
              {hasGameArt && <th className="game-art-cell" />}
              <th
                scope="col"
                className={hasGameArt ? "game-art-name" : undefined}
              >
                {t("embersPage.gameDefinition")}
              </th>
              <th scope="col" className="table-mobile-hidden">
                {t("embersPage.images")}
              </th>
              <th scope="col" className="table-mobile-hidden">
                {t("embersPage.requiredPorts")}
              </th>
              <th scope="col">{t("embersPage.updates")}</th>
              {hasUpdates && (
                <th scope="col" className="table-actions">
                  <span className="visually-hidden">{t("common.actions")}</span>
                </th>
              )}
            </tr>
          </thead>
          <tbody>
            {items.map((ember) => {
              const status = updates.get(ember.id);
              const updateURL = ember.update_url ?? ember.origin?.update_url;
              return (
                <TableRow key={ember.id} onOpen={() => setEditing(ember)}>
                  {hasGameArt && (
                    <td className="game-art-cell">
                      <GameArt src={ember.art_url} />
                    </td>
                  )}
                  <td
                    className={hasGameArt ? "game-art-name" : "table-primary"}
                  >
                    <button
                      type="button"
                      className="table-row-trigger"
                      aria-label={i18n.t("embersPage.editEmber", {
                        emberName: ember.name,
                      })}
                      onClick={() => setEditing(ember)}
                    >
                      {ember.name}
                    </button>
                    {ember.origin && (
                      <span className="row-description">
                        <Trans
                          i18nKey="embersPage.importedFrom"
                          t={i18n.t}
                          components={{
                            emberOriginFormat: <>{ember.origin.format}</>,
                          }}
                        />
                      </span>
                    )}
                    {ember.description && (
                      <span className="row-description">
                        {ember.description}
                      </span>
                    )}
                    <span className="row-id">{ember.id}</span>
                  </td>
                  <td className="table-mobile-hidden">
                    {Object.keys(ember.images).join(", ")}
                  </td>
                  <td className="table-mobile-hidden">
                    {ember.required_ports?.length ? (
                      <div className="pill-group">
                        {ember.required_ports.map((port) => (
                          <PortPill
                            key={`${port.container}/${port.protocol}`}
                            port={port.container}
                            protocol={port.protocol}
                            description={port.description}
                          />
                        ))}
                      </div>
                    ) : (
                      EMPTY_VALUE
                    )}
                  </td>
                  <td className="ember-updates">
                    {updateURL ? (
                      <>
                        <UpdateStatus status={status} />
                        {status?.error && (
                          <span className="row-description">
                            {status.error}
                          </span>
                        )}
                      </>
                    ) : (
                      t("embersPage.noUpdateURL")
                    )}
                  </td>
                  {hasUpdates && (
                    <td className="table-actions">
                      {canUpdate(ember) && (
                        <ActionGroup>
                          <Button
                            variant="primary"
                            disabled={busy !== null || checking}
                            onClick={() => void download(ember)}
                            loading={busy === ember.id}
                            loadingLabel={t("embersPage.downloading")}
                          >
                            {t("common.update")}
                          </Button>
                        </ActionGroup>
                      )}
                    </td>
                  )}
                </TableRow>
              );
            })}
          </tbody>
        </Table>
      </ContentPanel>
      <p className="list-summary" role="status">
        {loading
          ? t("common.loading")
          : t("embersPage.count", { count: items.length })}
      </p>
      {catalogOpen && (
        <EmberCatalogDialog
          installed={items}
          onClose={() => setCatalogOpen(false)}
          onPreview={(entry, preview) => {
            setCatalogOpen(false);
            setCreating(false);
            setEditing(null);
            setUpdate({ preview, url: entry.update_url });
            setImporting(true);
          }}
        />
      )}
      {(importing || editing) && (
        <ImportEmberDrawer
          key={editing?.id ?? "new"}
          ember={editing}
          initialPreview={update?.preview}
          initialSourceURL={update?.url}
          initialMode={creating && !editing ? "visual" : undefined}
          onClose={() => {
            setImporting(false);
            setCreating(false);
            setEditing(null);
            setUpdate(null);
          }}
          onImported={(ember) => {
            upsert(ember);
            void refresh();
            void refreshChecks();
          }}
          onDeleted={() => {
            if (editing) checks.remove(editing.id);
            void refresh();
          }}
        />
      )}
    </section>
  );
}
