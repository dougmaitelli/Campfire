import type { ServerConfiguration } from "../api/servers";
import { RestartPolicy } from "../contracts/domains";
import { serverPorts } from "./serverDefaults";

// Drafts can start as full server responses and carry transient port fields.
// Select only writable values, keeping inherited display values out of saves.
export function writableServerConfiguration(value: ServerConfiguration) {
  return {
    name: value.name,
    description: value.description,
    game_address: value.game_address ?? "",
    spark_id: value.spark_id,
    ember_id: value.ember_id,
    image: value.image,
    startup_command: value.startup_command ?? "",
    startup_override: value.startup_override ?? "",
    restart_policy: value.restart_policy ?? RestartPolicy.UnlessStopped,
    game_integration: value.game_integration ?? false,
    variables: value.variables,
    cpu_limit: value.cpu_limit,
    memory_mb: value.memory_mb,
    disk_mb: value.disk_mb,
    ports: serverPorts(value.ports),
  } satisfies Required<ServerConfiguration>;
}
