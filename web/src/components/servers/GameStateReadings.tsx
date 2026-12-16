import { useState } from "react";
import { ChevronDown } from "lucide-react";
import { formattingLocale } from "../../i18n";
import { RuntimeState } from "../../contracts/domains";
import { useTranslation } from "react-i18next";
import { gameStateFresh, type GameStateView } from "../../api/gameState";
import {
  gameStateFieldIDs,
  presentGameFields,
} from "../../utils/gameFieldPresentation";
import { GameFieldReading } from "./GameField";
import { containerFresh, type ResourceUsage } from "../../api/monitoring";
import "./game-state-readings.css";

export function GameStateReadings({
  game,
  now,
  usage,
  elapsed,
  runtimeState,
  busy = false,
  allowDetails = false,
}: {
  game: GameStateView | undefined;
  now: number;
  usage: ResourceUsage | undefined;
  elapsed: number;
  runtimeState?: string | undefined;
  busy?: boolean | undefined;
  allowDetails?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  if (!game) return null;
  const available =
    !busy &&
    usage?.state === RuntimeState.Running &&
    (runtimeState ?? usage.state) === "running" &&
    containerFresh(usage, elapsed) &&
    gameStateFresh(game, now);
  const state = available ? game.state : undefined;
  const ids = state ? gameStateFieldIDs(state) : [];
  const secondary = new Set(game.secondary_fields);
  const primaryIDs = ids.filter((id) => !secondary.has(id));
  const detailIDs = allowDetails ? ids.filter((id) => secondary.has(id)) : [];
  if (state && !primaryIDs.length && !detailIDs.length) return null;
  const readings = (fields: string[]) => (
    <dl>
      {presentGameFields(state, fields, t, i18n.resolvedLanguage ?? "en").map(
        (field) => (
          <GameFieldReading
            key={field.id}
            field={field}
            unavailable={t("serverIntegrations.valueUnavailable")}
          />
        ),
      )}
    </dl>
  );
  const primary = primaryIDs.length > 0 && readings(primaryIDs);
  const detailsLabel = t(
    expanded ? "gameState.hideDetails" : "gameState.showDetails",
  );
  const updated = t("gameState.lastUpdated", {
    time: new Date(game.updated_at * 1000).toLocaleString(formattingLocale()),
  });
  return (
    <div
      className="game-state-readings page-inset"
      role="group"
      aria-label={t("gameState.gameData")}
      title={updated}
      aria-description={updated}
      tabIndex={0}
    >
      {state ? (
        detailIDs.length ? (
          <>
            <div className="game-state-primary">
              {primary}
              <button
                className="game-state-disclosure"
                type="button"
                aria-label={detailsLabel}
                title={detailsLabel}
                aria-expanded={expanded}
                onClick={() => setExpanded(!expanded)}
              >
                <ChevronDown size={16} aria-hidden="true" />
              </button>
            </div>
            {expanded && readings(detailIDs)}
          </>
        ) : (
          primary
        )
      ) : (
        <span className="game-state-unavailable">
          {t("gameState.unavailable")}
        </span>
      )}
    </div>
  );
}
