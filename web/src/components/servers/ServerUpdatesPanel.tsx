import {
  ArrowRight,
  Box,
  ChevronDown,
  Flame,
  Gamepad2,
  ListChecks,
  RefreshCw,
  RotateCcw,
  Zap,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ServerAction, type RuntimeStatus } from "../../api/runtime";
import type { Server } from "../../api/servers";
import type { Spark } from "../../api/sparks";
import { Button } from "../forms/Button";
import type { LifecycleControlState } from "./lifecycleControlState";
import type { ServerControlAction } from "./ServerLifecycleControls";
import {
  serverUpdates,
  updateLabels,
  type ServerUpdate,
} from "./serverUpdates";
import "./server-updates.css";

const icons = {
  spark: Zap,
  ember: Flame,
  sync: RefreshCw,
  game: Gamepad2,
  runtime: Box,
  restart: RotateCcw,
};

export function ServerUpdatesPanel({
  server,
  status,
  spark,
  sparkHref,
  management,
  controls,
  onAction,
}: {
  server: Server;
  status: RuntimeStatus | undefined;
  spark: Spark | undefined;
  sparkHref: string | undefined;
  management: {
    busy: boolean;
    canApplyRevision: boolean;
    canSyncConfiguration: boolean;
    reviewEmber: () => void;
    syncConfiguration: () => void;
  };
  controls: LifecycleControlState;
  onAction: (action: ServerControlAction) => void;
}) {
  const { t } = useTranslation();
  const [manualOpen, setManualOpen] = useState<boolean>();
  const updates = serverUpdates(server, status, spark?.agent_update_available);
  const open = manualOpen ?? updates.length === 1;
  const busy = management.busy || status?.busy === true;
  const title = t("serverOperationsPage.updatesAndPendingChanges");

  function content(update: ServerUpdate) {
    switch (update) {
      case "spark":
        return {
          detail:
            spark?.agent_version && spark.latest_agent_version
              ? `${server.spark_name} · ${spark.agent_version} → ${spark.latest_agent_version}`
              : server.spark_name,
          action: sparkHref && (
            <a href={sparkHref}>
              {t("serverOperationsPage.viewSpark")}
              <ArrowRight aria-hidden="true" />
            </a>
          ),
        };
      case "ember":
        return {
          detail: t(
            management.canApplyRevision
              ? "emberUpdate.description"
              : "emberUpdate.askAdministrator",
          ),
          action: management.canApplyRevision && (
            <Button
              size="small"
              disabled={busy}
              onClick={management.reviewEmber}
            >
              {t("emberUpdate.review")}
            </Button>
          ),
        };
      case "sync":
        return {
          detail: t("emberUpdate.syncDescription"),
          action: management.canSyncConfiguration && (
            <Button
              size="small"
              disabled={busy}
              onClick={management.syncConfiguration}
            >
              {t("emberUpdate.sync")}
            </Button>
          ),
        };
      case "game":
        return {
          detail: t(
            updates.includes("ember")
              ? "serverOperationsPage.gameUpdateRequiresReview"
              : "serverOperationsPage.gameUpdateImpact",
          ),
          action: controls.showGameUpdate && (
            <Button
              size="small"
              disabled={!controls.canUpdateGame}
              onClick={() => onAction(ServerAction.Update)}
            >
              {t("serverOperationsPage.updateGameFiles")}
            </Button>
          ),
        };
      case "runtime":
        return {
          detail: t(
            controls.running
              ? "serverOperationsPage.updateRuntimeRunning"
              : "serverOperationsPage.updateRuntimeStopped",
          ),
          action: controls.showRuntimeUpdate && (
            <Button
              size="small"
              disabled={!controls.canUpdateRuntime}
              onClick={() => onAction(ServerAction.UpdateRuntime)}
            >
              {t("serverOperationsPage.updateRuntimeImage")}
            </Button>
          ),
        };
      case "restart":
        return {
          detail: t("emberUpdate.pendingChanges"),
          action: controls.showPower && (
            <Button
              size="small"
              disabled={!controls.canRestart}
              onClick={() => onAction(ServerAction.Restart)}
            >
              {t("serverOperationsPage.restartServer")}
            </Button>
          ),
        };
    }
  }

  return (
    <>
      <span
        className="visually-hidden"
        role="status"
        aria-live="polite"
        aria-atomic="true"
      >
        {title}: {updates.length}
      </span>
      {updates.length > 0 && (
        <details
          className="server-updates page-inset"
          aria-label={title}
          open={open}
          onToggle={(event) => {
            // The browser also fires toggle when polling changes the default.
            if (event.currentTarget.open !== open)
              setManualOpen(event.currentTarget.open);
          }}
        >
          <summary>
            <ListChecks aria-hidden="true" />
            {title}
            <span>{updates.length}</span>
            <ChevronDown aria-hidden="true" />
          </summary>
          <ul>
            {updates.map((update) => {
              const Icon = icons[update];
              const { detail, action } = content(update);
              return (
                <li key={update}>
                  <Icon aria-hidden="true" />
                  <strong>{t(updateLabels[update])}</strong>
                  <span>{detail}</span>
                  {action}
                </li>
              );
            })}
          </ul>
        </details>
      )}
    </>
  );
}
