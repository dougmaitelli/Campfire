import { writableServerConfiguration } from "./serverConfiguration";
import type { ServerConfiguration } from "../api/servers";

export type ConfigurationChange = "added" | "changed" | "removed";
export interface ServerConfigurationChanges {
  fields: Partial<
    Record<Exclude<keyof ServerConfiguration, "variables">, "changed">
  >;
  variables: Record<string, ConfigurationChange>;
}

const generalFields = [
  "name",
  "description",
  "game_address",
  "image",
  "startup_command",
  "startup_override",
  "game_integration",
  "restart_policy",
] as const;
const resourceLimits = ["cpu_limit", "memory_mb", "disk_mb"] as const;

export function changedServerSteps(
  changes: ServerConfigurationChanges | undefined,
  managedChanges: number,
) {
  const variables =
    managedChanges > 0 || Object.keys(changes?.variables ?? {}).length > 0;
  return {
    general: generalFields.some((key) => !!changes?.fields[key]),
    resources:
      !!changes?.fields.ports ||
      resourceLimits.some((key) => !!changes?.fields[key]),
    variables,
    review: variables || Object.keys(changes?.fields ?? {}).length > 0,
  };
}

// Compare saved server values only; inherited Ember defaults are not a baseline.
export function serverConfigurationChanges(
  saved: ServerConfiguration,
  proposed: ServerConfiguration,
): ServerConfigurationChanges {
  const before = writableServerConfiguration(saved);
  const after = writableServerConfiguration(proposed);
  const fields: ServerConfigurationChanges["fields"] = {};
  for (const key of [
    ...generalFields,
    ...resourceLimits,
    "spark_id",
    "ember_id",
  ] as const) {
    if (before[key] !== after[key]) fields[key] = "changed";
  }
  if (JSON.stringify(before.ports) !== JSON.stringify(after.ports))
    fields.ports = "changed";

  const variables: Record<string, ConfigurationChange> = {};
  for (const name of new Set([
    ...Object.keys(before.variables),
    ...Object.keys(after.variables),
  ])) {
    if (!Object.hasOwn(after.variables, name)) variables[name] = "removed";
    else if (!Object.hasOwn(before.variables, name)) variables[name] = "added";
    else if (before.variables[name] !== after.variables[name])
      variables[name] = "changed";
  }
  return { fields, variables };
}
