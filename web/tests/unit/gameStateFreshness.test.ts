import { expect, test } from "vitest";
import { gameStateFresh } from "../../src/api/gameState";
import { GameLimits } from "../../src/config/policies";

test("game state uses Campfire's receipt timestamp and the shared UI freshness window", () => {
  const view = { updated_at: 1000, state: { players: 3 } };
  expect(gameStateFresh(view, 1000)).toBe(true);
  expect(gameStateFresh(view, 1000 + GameLimits.StateFreshSeconds - 1)).toBe(
    true,
  );
  expect(gameStateFresh(view, 1000 + GameLimits.StateFreshSeconds)).toBe(false);
  expect(gameStateFresh(view, 999)).toBe(false);
  expect(gameStateFresh({ updated_at: 1000 }, 1001)).toBe(false);
});
