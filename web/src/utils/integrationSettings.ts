import type { ServerIntegrationInput } from "../api/integrations";

// Keep changes that only stop existing publishing available while Discord is
// unreachable or its permissions have been revoked. The backend enforces this
// same rule before authorizing an enabled destination or new publishing work.
export function needsIntegrationPublishingCheck(
  previous: ServerIntegrationInput | null,
  next: ServerIntegrationInput,
) {
  if (!next.enabled) return false;
  if (
    !previous ||
    !previous.enabled ||
    previous.integration_id !== next.integration_id ||
    previous.channel_id !== next.channel_id
  )
    return true;
  if (
    next.card.enabled &&
    (!previous.card.enabled ||
      JSON.stringify(previous.card.fields) !== JSON.stringify(next.card.fields))
  )
    return true;
  const existing = new Set(previous.subscriptions.map(subscriptionKey));
  return next.subscriptions.some(
    (item) => !existing.has(subscriptionKey(item)),
  );
}

// Filter names form a map in Panel; the rules themselves stay ordered.
function subscriptionKey({
  category,
  rules,
}: ServerIntegrationInput["subscriptions"][number]) {
  return JSON.stringify([
    category,
    rules?.map(({ type, fields }) => [
      type,
      fields &&
        Object.keys(fields)
          .sort()
          .map((name) => [name, fields[name]]),
    ]),
  ]);
}
