import {
  apiDelete,
  apiFetch,
  apiJSON,
  expectStatus,
  readJSON,
  readJSONArray,
} from "./client";
import type { PermissionID } from "./permissions";
import type {
  RuntimeState,
  NotificationCategory,
  IntegrationCardState,
} from "../contracts/domains";
import type { PresentedGameField } from "../utils/gameFieldPresentation";
import { type GameFieldLabels } from "./gameFields";

export interface DiscordChannel {
  id: string;
  name: string;
  available: boolean;
  missing: string[];
}

export interface DiscordGuild {
  id: string;
  name: string;
}

export interface DiscordStatus {
  invite_url: string;
  configured: boolean;
  enabled: boolean;
  healthy: boolean;
  configuration: {
    bot_id: string;
    bot_name: string;
    guild_id: string;
    guild_name: string;
  };
  channels: DiscordChannel[];
  required_permissions: string[];
  checked_at: number;
  error: string;
}

export async function discordStatus(
  signal?: AbortSignal,
): Promise<DiscordStatus> {
  return readJSON<DiscordStatus>(
    await apiFetch("/api/v1/integrations/discord", signal ? { signal } : {}),
  );
}

export async function previewDiscord(
  token: string,
  signal?: AbortSignal,
): Promise<{
  bot: { id: string; username: string };
  guilds: DiscordGuild[];
  invite_url: string;
  guild_error?: string | undefined;
}> {
  return readJSON<{
    bot: { id: string; username: string };
    guilds: DiscordGuild[];
    invite_url: string;
    guild_error?: string | undefined;
  }>(
    await apiJSON(
      "/api/v1/integrations/discord/preview",
      { token },
      signal ? { signal } : {},
    ),
  );
}

export async function saveDiscord(input: {
  enabled: boolean;
  guild_id: string;
  token: string;
}): Promise<DiscordStatus> {
  return readJSON<DiscordStatus>(
    await apiJSON("/api/v1/integrations/discord", input, { method: "PUT" }),
  );
}

export async function removeDiscord(): Promise<void> {
  await apiDelete("/api/v1/integrations/discord");
}

export async function discordChannels(
  signal?: AbortSignal,
): Promise<DiscordChannel[]> {
  return readJSONArray<DiscordChannel>(
    await apiFetch(
      "/api/v1/integrations/discord/channels",
      signal ? { signal } : {},
    ),
  );
}

export async function testDiscord(channelID: string): Promise<void> {
  const response = await apiJSON("/api/v1/integrations/discord/test", {
    channel_id: channelID,
  });
  await expectStatus(response, 204);
}

export { NotificationCategory } from "../contracts/domains";

export interface ServerIntegrationInput {
  integration_id: string;
  enabled: boolean;
  channel_id: string;
  subscriptions: {
    category: NotificationCategory;
    rules?: { type: string; fields?: Record<string, string> }[];
  }[];
  card: { enabled: boolean; fields: string[] };
}

export interface IntegrationConnection {
  id: string;
  provider: string;
  name: string;
  enabled: boolean;
}

export interface ServerIntegrationSettings extends ServerIntegrationInput {
  id: string;
  configured: boolean;
  available: boolean;
  guild_name: string;
  sources: { id: NotificationCategory; permission: PermissionID }[];
  card_status: IntegrationCardStatus;
}

export interface ServerIntegrationList {
  field_labels?: GameFieldLabels;
  connections: IntegrationConnection[];
  configured: boolean;
  available: boolean;
  guild_name: string;
  sources: ServerIntegrationSettings["sources"];
  items: ServerIntegrationSettings[];
}

export interface IntegrationCardStatus {
  state: IntegrationCardState;
  error: string;
  next_attempt_at: number;
  can_retry: boolean;
}

function serverIntegrationURL(serverID: string) {
  return `/api/v1/servers/${encodeURIComponent(serverID)}/integrations/discord`;
}

function bindingURL(serverID: string, bindingID: string) {
  return `${serverIntegrationURL(serverID)}/${encodeURIComponent(bindingID)}`;
}

export async function listServerDiscord(
  serverID: string,
  signal?: AbortSignal,
): Promise<ServerIntegrationList> {
  return readJSON<ServerIntegrationList>(
    await apiFetch(serverIntegrationURL(serverID), signal ? { signal } : {}),
  );
}

export async function serverDiscordSettings(
  serverID: string,
  bindingID: string,
  signal?: AbortSignal,
): Promise<ServerIntegrationSettings> {
  return readJSON<ServerIntegrationSettings>(
    await apiFetch(bindingURL(serverID, bindingID), signal ? { signal } : {}),
  );
}

export async function serverDiscordChannels(
  serverID: string,
  connectionID: string,
  signal?: AbortSignal,
): Promise<DiscordChannel[]> {
  return readJSONArray<DiscordChannel>(
    await apiFetch(
      `${serverIntegrationURL(serverID)}/channels?${new URLSearchParams({ integration_id: connectionID })}`,
      signal ? { signal } : {},
    ),
  );
}

export interface ServerIntegrationChanges {
  upserts: { id: string; settings: ServerIntegrationInput }[];
  remove_ids: string[];
}

export async function saveServerIntegrationChanges(
  serverID: string,
  changes: ServerIntegrationChanges,
): Promise<ServerIntegrationSettings[]> {
  return readJSONArray<ServerIntegrationSettings>(
    await apiJSON(serverIntegrationURL(serverID), changes, { method: "PUT" }),
  );
}

export async function retryIntegrationCard(
  serverID: string,
  bindingID: string,
): Promise<void> {
  const response = await apiJSON(
    `${bindingURL(serverID, bindingID)}/card/retry`,
    {},
  );
  await expectStatus(response, 204);
}

export interface RenderedIntegrationCard {
  embeds: {
    title: string;
    color?: number;
    fields: { name: string; value: string; inline?: boolean }[];
    footer: { text: string };
  }[];
}

export interface IntegrationCard {
  name: string;
  state: RuntimeState;
  addresses: string[];
  expires_at: number;
  fields: PresentedGameField[];
  preview: RenderedIntegrationCard;
  expired_preview: RenderedIntegrationCard;
}

export async function previewIntegrationCard(
  serverID: string,
  fields: string[],
  signal: AbortSignal,
): Promise<IntegrationCard> {
  const query = new URLSearchParams();
  for (const field of fields) query.append("field", field);
  return readJSON<IntegrationCard>(
    await apiFetch(`${serverIntegrationURL(serverID)}/card?${query}`, {
      signal,
    }),
  );
}
