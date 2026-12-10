import { expect, test } from "vitest";
import { gameFieldLabel } from "../../src/api/gameFields";
import { gameEventFieldLabel } from "../../src/api/gameEvents";

test("field labels are optional plain text with exact key fallback", () => {
  expect(gameFieldLabel({ game_mode: "Game mode" }, "game_mode")).toBe(
    "Game mode",
  );
  expect(gameFieldLabel(undefined, "game_mode")).toBe("game_mode");
  expect(gameFieldLabel({}, "constructor")).toBe("constructor");
});

test("filter labels respect event type and fall back when all-types labels disagree", () => {
  const options = {
    types: ["player.joined", "player.left"],
    fields: { player: ["Alex"], state: ["ready"] },
    field_labels: {
      "player.joined": { player: "Joining player", state: "Status" },
      "player.left": { player: "Leaving player", state: "Status" },
    },
  };
  expect(gameEventFieldLabel(options, "player.joined", "player")).toBe(
    "Joining player",
  );
  expect(gameEventFieldLabel(options, "player.left", "player")).toBe(
    "Leaving player",
  );
  expect(gameEventFieldLabel(options, "", "player")).toBe("player");
  expect(gameEventFieldLabel(options, "", "state")).toBe("Status");
  expect(gameEventFieldLabel(options, "unknown", "player")).toBe("player");
  expect(gameEventFieldLabel(options, "constructor", "name")).toBe("name");
});
