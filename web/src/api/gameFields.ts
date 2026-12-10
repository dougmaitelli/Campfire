export type GameFieldLabels = Record<string, string>;

export function gameFieldLabel(
  labels: GameFieldLabels | undefined,
  key: string,
): string {
  return labels && Object.hasOwn(labels, key) ? labels[key]! : key;
}
