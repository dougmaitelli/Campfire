import { expect, test } from "vitest";
import {
  gameStateFieldIDs,
  presentGameFields,
} from "../../src/utils/gameFieldPresentation";

test("list fields preserve order, labels, scalar formatting, and empty versus missing", () => {
  const state = {
    fields: {
      player_names: ["Alex", "Sam", "Alex"],
      mixed: ["Round", 1234, true, false, "  "],
      empty: [],
      blank: ["", " "],
    },
    field_labels: { player_names: "Online players" },
  };
  const ids = [
    "field.player_names",
    "field.mixed",
    "field.empty",
    "field.blank",
    "field.missing",
  ];
  expect(gameStateFieldIDs(state)).toEqual(ids.slice(0, -1));
  expect(presentGameFields(state, ids)).toEqual([
    {
      id: ids[0],
      name: "Online players",
      value: "Alex, Sam, Alex",
      available: true,
    },
    {
      id: ids[1],
      name: "mixed",
      value: "Round, 1,234, Yes, No",
      available: true,
    },
    { id: ids[2], name: "empty", value: "None", available: true },
    { id: ids[3], name: "blank", value: "None", available: true },
    { id: ids[4], name: "missing", value: "", available: false },
  ]);
  expect(presentGameFields(undefined, ids.slice(0, 1))[0]).toMatchObject({
    available: false,
    value: "",
  });
  expect(
    presentGameFields(state, ["field.empty"], (key) =>
      key === "gameState.emptyList" ? "Empty list" : key,
    )[0]?.value,
  ).toBe("Empty list");
});
