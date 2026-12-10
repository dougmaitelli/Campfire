import { formattingLocale } from "../../i18n";
import { useTranslation } from "react-i18next";
import { Server } from "lucide-react";
import { CopyableText } from "../forms/CopyableText";
import type { PublicStatusEntry } from "../../api/statusPages";
import { PublicServerState } from "../../contracts/domains";
import { gameStateFresh } from "../../api/gameState";
import { PublicStatusPolicy } from "../../config/policies";
import { presentGameFields } from "../../utils/gameFieldPresentation";
import { GameArt } from "../media/GameArt";
import { StatusPill } from "../status/StatusPill";
import { GameFieldReading } from "./GameField";
import { AvailabilityHistory } from "./AvailabilityHistory";
import "./game-state-readings.css";

// Presentation consumes only the public projection, never private server APIs.
export function PublicServerStatus({
  entry,
  now,
  failed,
}: {
  entry: PublicStatusEntry;
  now: number;
  failed: boolean;
}) {
  const { t, i18n } = useTranslation();
  const age = now - entry.observed_at;
  const state =
    failed ||
    entry.observed_at <= 0 ||
    age < 0 ||
    age >= PublicStatusPolicy.FreshSeconds
      ? PublicServerState.Unknown
      : entry.state;
  const game =
    state === PublicServerState.Online &&
    entry.game_state &&
    gameStateFresh(entry.game_state, now)
      ? entry.game_state.state
      : undefined;
  return (
    <li className="public-status-entry">
      {entry.history && <AvailabilityHistory history={entry.history} />}
      <span className="public-status-server-icon" aria-hidden="true">
        <GameArt src={entry.art_url} fallback={<Server size={24} />} />
      </span>
      <div className="public-status-server-details">
        <h3>{entry.name}</h3>
        {entry.game_address && (
          <p className="public-status-address">
            <CopyableText
              value={entry.game_address}
              copyLabel={t("statusPages.copyAddress", { name: entry.name })}
              copiedLabel={t("statusPages.addressCopied", { name: entry.name })}
              failedLabel={t("statusPages.addressCopyFailed")}
            />
          </p>
        )}
      </div>
      <StatusPill
        tone={
          state === PublicServerState.Online
            ? "positive"
            : state === PublicServerState.Offline
              ? "negative"
              : "neutral"
        }
      >
        {t(`statusPages.states.${state}`)}
      </StatusPill>
      <div className="public-status-footer">
        {entry.game_state && (
          <div
            className="game-state-readings public-status-game-state"
            role="group"
            aria-label={t("gameState.gameData")}
          >
            {game ? (
              <dl>
                {presentGameFields(
                  game,
                  undefined,
                  t,
                  i18n.resolvedLanguage ?? "en",
                ).map((field) => (
                  <GameFieldReading
                    key={field.id}
                    field={field}
                    unavailable={t("serverIntegrations.valueUnavailable")}
                  />
                ))}
              </dl>
            ) : (
              <span className="game-state-unavailable">
                {t("gameState.unavailable")}
              </span>
            )}
          </div>
        )}
        <p className="public-status-checked">
          {entry.observed_at > 0
            ? t("statusPages.observed", {
                time: new Date(entry.observed_at * 1000).toLocaleString(
                  formattingLocale(),
                ),
              })
            : t("statusPages.noObservation")}
        </p>
      </div>
    </li>
  );
}
