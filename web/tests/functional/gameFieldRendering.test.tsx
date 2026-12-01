import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import i18n from "../../src/i18n";
import { GameStateReadings } from "../../src/components/servers/GameStateReadings";
import { RuntimeState } from "../../src/contracts/domains";
import type { ResourceUsage } from "../../src/api/monitoring";

const usage: ResourceUsage = {
  server_id: "server",
  state: RuntimeState.Running,
  cpu_percent: 0,
  memory_bytes: 0,
  disk_bytes: 0,
  sampled_at: 100,
  disk_sampled_at: 100,
  sample_age_seconds: 0,
  disk_age_seconds: 0,
  container_error: "",
  disk_error: "",
  disk_quota_enforced: false,
  disk_quota_error: "",
};

test("server readings render list fields as text and clear stale player names", () => {
  const props = {
    now: 100,
    elapsed: 0,
    usage,
    game: {
      updated_at: 100,
      state: {
        fields: { player_names: ["Alex", "<script>Sam</script>"] },
        field_labels: { player_names: "Online players" },
      },
    },
  };
  const { container, rerender } = render(<GameStateReadings {...props} />);
  expect(screen.getByText("Online players")).toBeTruthy();
  expect(screen.getByText("Alex, <script>Sam</script>")).toBeTruthy();
  expect(container.querySelector("script")).toBeNull();
  rerender(
    <GameStateReadings
      {...props}
      game={{
        ...props.game,
        state: {
          ...props.game.state,
          fields: { player_names: [] },
        },
      }}
    />,
  );
  expect(screen.getByText("None")).toBeTruthy();
  rerender(<GameStateReadings {...props} now={160} />);
  expect(screen.queryByText("Alex, <script>Sam</script>")).toBeNull();
});

test("secondary readings expand as one group across live updates, but not across console visits", () => {
  const props = { now: 100, elapsed: 0, usage };
  const game = {
    updated_at: 100,
    secondary_fields: ["capacity", "field.mods"],
    state: { players: 3, capacity: 20, fields: { mods: ["Core", "Extra"] } },
  };
  const { rerender } = render(<GameStateReadings {...props} game={game} />);
  expect(screen.queryByRole("button")).toBeNull();
  expect(screen.getByText("3")).toBeTruthy();
  expect(screen.queryByText("20")).toBeNull();
  rerender(<GameStateReadings {...props} game={game} allowDetails />);
  expect(screen.queryByText("Core, Extra")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Show details" }));
  expect(screen.getByText("Core, Extra")).toBeTruthy();
  expect(screen.getByText("20")).toBeTruthy();
  rerender(
    <GameStateReadings
      {...props}
      game={{ ...game, state: { players: 1 } }}
      allowDetails
    />,
  );
  expect(screen.queryByRole("button")).toBeNull();
  rerender(<GameStateReadings {...props} game={game} allowDetails />);
  expect(
    screen
      .getByRole("button", { name: "Hide details" })
      .getAttribute("aria-expanded"),
  ).toBe("true");
  expect(screen.getByText("Core, Extra")).toBeTruthy();
  rerender(
    <GameStateReadings key="new-visit" {...props} game={game} allowDetails />,
  );
  expect(screen.queryByText("Core, Extra")).toBeNull();
});

test("server readings preserve translated labels, display labels, and raw-key fallbacks", async () => {
  i18n.addResourceBundle("test", "translation", {
    gameState: {
      players: "Connected players",
      capacity: "Player limit",
      playersWithCapacity: "{{players}} of {{capacity}}",
      no: "No",
      yes: "Yes",
    },
  });
  await i18n.changeLanguage("test");
  const { container } = render(
    <GameStateReadings
      now={100}
      elapsed={0}
      usage={usage}
      game={{
        updated_at: 100,
        state: {
          players: 0,
          capacity: 20,
          fields: { world: "Meadows", raw_key: false, players: true },
          field_labels: { world: "World name", players: "Player tracking" },
        },
      }}
    />,
  );
  expect(
    [...container.querySelectorAll("dt")].map((element) => element.textContent),
  ).toEqual(["Connected players", "World name", "raw_key", "Player tracking"]);
  expect(screen.getByText("0 of 20")).toBeTruthy();
  expect(screen.queryByText("Player limit")).toBeNull();
  expect(screen.getByText("No")).toBeTruthy();
  expect(screen.getByText("Yes")).toBeTruthy();
});
