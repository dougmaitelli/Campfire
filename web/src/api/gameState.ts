import { GameLimits } from "../config/policies";
import { type GameFieldLabels } from "./gameFields";
export type GameStateScalar = string | number | boolean;
export type GameStateFieldValue = GameStateScalar | GameStateScalar[];

export interface GameState {
  players?: number;
  capacity?: number;
  fields?: Record<string, GameStateFieldValue>;
  field_labels?: GameFieldLabels;
}

export interface GameStateView {
  secondary_fields?: string[];
  state?: GameState;
  updated_at: number;
}

export function gameStateFresh(view: GameStateView, now: number): boolean {
  return (
    view.state !== undefined &&
    now >= view.updated_at &&
    now - view.updated_at < GameLimits.StateFreshSeconds
  );
}
