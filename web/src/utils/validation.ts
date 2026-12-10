export function isEnumValue<T extends string>(
  values: Readonly<Record<string, T>>,
  value: unknown,
): value is T {
  return (
    typeof value === "string" && Object.values(values).includes(value as T)
  );
}
