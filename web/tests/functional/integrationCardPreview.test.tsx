import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import {
  previewIntegrationCard,
  type IntegrationCard,
} from "../../src/api/integrations";
import { IntegrationCardPreview } from "../../src/components/servers/IntegrationCardPreview";
import { RuntimeState } from "../../src/contracts/domains";
import i18n from "../../src/i18n";

vi.mock("../../src/api/integrations", () => ({
  previewIntegrationCard: vi.fn(),
}));

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const card: IntegrationCard = {
  name: "Game server",
  state: RuntimeState.Running,
  addresses: ["games.example.test:25565"],
  expires_at: 0,
  fields: [
    {
      id: "players",
      name: "Players",
      value: "3",
      available: true,
    },
  ],
  preview: {
    embeds: [
      {
        title: "Game server",
        color: 0x80b976,
        fields: [
          { name: "Status", value: "Running", inline: true },
          { name: "Address", value: "games.example.test:25565" },
          { name: "Players", value: "3", inline: true },
        ],
        footer: { text: "Campfire server" },
      },
    ],
  },
  expired_preview: {
    embeds: [
      {
        title: "Game server",
        color: 0xd46c69,
        fields: [
          { name: "Status", value: "Unknown", inline: true },
          { name: "Address", value: "games.example.test:25565" },
          { name: "Players", value: "Unavailable" },
        ],
        footer: { text: "Campfire server" },
      },
    ],
  },
};

test("preview fetches only on input changes while local expiry still advances", async () => {
  vi.useFakeTimers();
  const request = vi
    .mocked(previewIntegrationCard)
    .mockReset()
    .mockResolvedValue({
      ...card,
      expires_at: Math.floor(Date.now() / 1000) + 10,
    });
  const view = render(
    <IntegrationCardPreview serverID="server" fields={["players"]} />,
  );
  await act(async () => {});
  expect(screen.getByText("Running")).toBeTruthy();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(15000);
  });
  expect(request).toHaveBeenCalledTimes(1);
  expect(screen.getByText("Unknown")).toBeTruthy();
  view.rerender(
    <IntegrationCardPreview serverID="server" fields={["players"]} />,
  );
  expect(request).toHaveBeenCalledTimes(1);
  request.mockRejectedValueOnce(new Error("New preview failed"));
  await act(async () => {
    view.rerender(
      <IntegrationCardPreview serverID="server" fields={["address"]} />,
    );
  });
  expect(request).toHaveBeenCalledTimes(2);
  expect(screen.getByText("New preview failed")).toBeTruthy();
  expect(screen.queryByText("Game server")).toBeNull();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(15000);
  });
  expect(request).toHaveBeenCalledTimes(2);
  request.mockResolvedValueOnce(card);
  await act(async () => {
    view.rerender(
      <IntegrationCardPreview serverID="other" fields={["address"]} />,
    );
  });
  expect(request).toHaveBeenCalledTimes(3);
  expect(screen.getByText("Game server")).toBeTruthy();
});

test("preview preserves Discord color, field order, inline layout and literal text", async () => {
  const response = structuredClone(card);
  const embed = response.preview.embeds[0]!;
  embed.color = 0x012345;
  embed.fields[1]!.inline = false;
  embed.fields[1]!.value = "one.example.test:25565\ntwo.example.test:25565";
  embed.fields.push({
    name: "Server.status…",
    value: "**Sam**, @everyone…",
    inline: true,
  });
  response.fields.push({
    id: "field.details",
    name: "Server status",
    value: "unbounded value",
    available: true,
  });
  vi.mocked(previewIntegrationCard).mockResolvedValue(response);
  const { container } = render(
    <IntegrationCardPreview
      serverID="server"
      fields={["players", "field.details"]}
    />,
  );
  await screen.findByText("Game server");
  const cardElement = container.querySelector<HTMLElement>(
    ".integration-server-card",
  );
  expect(cardElement?.style.borderLeftColor).toBe("rgb(1, 35, 69)");
  expect(
    Array.from(container.querySelectorAll("dl > div"), (group) => [
      group.querySelector("dt")?.textContent,
      group.querySelector("dd")?.textContent,
      group.hasAttribute("data-inline"),
    ]),
  ).toEqual([
    ["Status", "Running", true],
    ["Address", "one.example.test:25565\ntwo.example.test:25565", false],
    ["Players", "3", true],
    ["Server.status…", "**Sam**, @everyone…", true],
  ]);
  expect(screen.queryByText("unbounded value")).toBeNull();
  expect(container.querySelector(".status-pill")).toBeNull();
});

test("expired preview uses the server's unknown presentation and hides stale values", async () => {
  vi.mocked(previewIntegrationCard).mockResolvedValue({
    ...card,
    expires_at: 1,
  });
  const { container } = render(
    <IntegrationCardPreview serverID="server" fields={["players"]} />,
  );
  await screen.findByText("Game server");
  expect(container.querySelector("dd")?.textContent).toBe("Unknown");
  const cardElement = container.querySelector<HTMLElement>(
    ".integration-server-card",
  );
  expect(cardElement?.style.borderLeftColor).toBe("rgb(212, 108, 105)");
  expect(screen.getByText("games.example.test:25565")).toBeTruthy();
  expect(screen.getByText("Unavailable")).toBeTruthy();
  expect(screen.queryByText("3")).toBeNull();
});

test("preview preserves Discord embed continuation and English publication locale", async () => {
  i18n.addResourceBundle("test", "translation", {
    gameState: { players: "Connected players" },
  });
  await i18n.changeLanguage("test");
  const response = structuredClone(card);
  response.preview.embeds.push({
    title: "Additional server details",
    fields: [{ name: "World name", value: "Meadows" }],
    footer: { text: "Campfire server" },
  });
  vi.mocked(previewIntegrationCard).mockResolvedValue(response);
  const { container } = render(
    <IntegrationCardPreview serverID="server" fields={["players"]} />,
  );
  await screen.findByText("Additional server details");
  expect(container.querySelectorAll(".integration-server-card")).toHaveLength(
    2,
  );
  expect(screen.getByText("Players")).toBeTruthy();
  expect(screen.getByText("World name")).toBeTruthy();
  expect(screen.queryByText("Connected players")).toBeNull();
});
