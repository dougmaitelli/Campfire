import type { RuntimeStatus } from "../../api/runtime";
import "./server-review.css";
import i18n from "../../i18n";
import { GameAddressReading } from "./GameAddressReading";
import { useTranslation, Trans } from "react-i18next";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import type { ServerConfiguration } from "../../api/servers";
import { RestartPolicy } from "../../contracts/domains";
import { PortGroups } from "../network/PortGroups";
import { formatDisplayValue } from "../../utils/formatDisplayValue";
import { formatBytes, BYTES_PER_MEBIBYTE } from "../../utils/formatBytes";
import type { ReactNode } from "react";
import { ToggleSwitch } from "../forms/ToggleSwitch";
import type { ServerConfigurationChanges } from "../../utils/serverConfigurationChanges";

import { sameBindings } from "../../utils/runningResources";

export function ServerReview({
  running,
  value,
  gameAddressDefault,
  gameAddressPort,
  gameAddressSpark,
  name,
  sparkName,
  emberName,
  portDescriptions,
  pendingSparkPorts,
  variableTypes,
  changes,
  notice = i18n.t(
    "serverReview.savingReservesTheseResourcesAndPortsTheServerWillRemain",
  ),
}: {
  value: ServerConfiguration;
  running?: RuntimeStatus["running_resources"];
  gameAddressDefault?: string | undefined;
  gameAddressPort?: number | undefined;
  gameAddressSpark?: string | undefined;
  name?: ReactNode;
  sparkName: ReactNode;
  emberName: ReactNode;
  portDescriptions?: Record<string, string> | undefined;
  pendingSparkPorts?: ServerConfiguration["ports"];
  variableTypes?: Record<string, string> | undefined;
  changes?: ServerConfigurationChanges | undefined;
  notice?: string | undefined;
}) {
  const { t } = useTranslation();
  function compared<T>(
    current: T | undefined,
    saved: T,
    format: (v: T) => ReactNode,
    equal = (a: T, b: T) => a === b,
  ) {
    if (current === undefined || equal(current, saved)) return format(saved);
    return (
      <div className="resource-comparison">
        <div title={t("serverDetailsDrawer.inUse")}>
          <span className="visually-hidden">
            {t("serverDetailsDrawer.inUse")}:{" "}
          </span>
          {format(current)}
        </div>
        <span aria-hidden="true">→</span>
        <div title={t("serverDetailsDrawer.saved")}>
          <span className="visually-hidden">
            {t("serverDetailsDrawer.saved")}:{" "}
          </span>
          {format(saved)}
        </div>
      </div>
    );
  }
  return (
    <>
      <DetailsList>
        <DetailItem label={t("common.name")} change={changes?.fields.name}>
          {name ?? value.name}
        </DetailItem>
        <DetailItem
          label={t("common.description")}
          change={changes?.fields.description}
        >
          {formatDisplayValue(value.description)}
        </DetailItem>
        <DetailItem
          label={t("serverDrawer.publicGameAddress")}
          change={changes?.fields.game_address}
        >
          <GameAddressReading
            override={value.game_address}
            host={gameAddressDefault}
            port={gameAddressPort}
            spark={gameAddressSpark}
          />
        </DetailItem>
        <DetailItem label={t("common.spark")} change={changes?.fields.spark_id}>
          {sparkName}
        </DetailItem>
        <DetailItem label={t("common.ember")} change={changes?.fields.ember_id}>
          {emberName}
        </DetailItem>
        <DetailItem
          label={t("serverReview.image")}
          change={changes?.fields.image}
        >
          {value.image}
        </DetailItem>
        <DetailItem
          label={t("restartPolicy.label")}
          change={changes?.fields.restart_policy}
        >
          {t(
            `restartPolicy.${value.restart_policy ?? RestartPolicy.UnlessStopped}`,
          )}
        </DetailItem>
        <DetailItem
          label={t("serverDrawer.gameIntegration")}
          change={changes?.fields.game_integration}
        >
          <ToggleSwitch
            aria-label={t("serverDrawer.gameIntegration")}
            checked={value.game_integration ?? false}
            disabled
          />
        </DetailItem>
        {(!!value.startup_command || !!changes?.fields.startup_command) && (
          <DetailItem
            label={t("serverReview.startupCommand")}
            change={changes?.fields.startup_command}
          >
            {formatDisplayValue(value.startup_command)}
          </DetailItem>
        )}
        {(!!value.startup_override || !!changes?.fields.startup_override) && (
          <DetailItem
            label={t("serverDrawer.customStartupCommand")}
            change={changes?.fields.startup_override}
          >
            <code>
              {value.startup_override?.length
                ? value.startup_override
                : t("serverDrawer.resetStartupCommand")}
            </code>
          </DetailItem>
        )}
        <DetailItem label={t("common.cpu")} change={changes?.fields.cpu_limit}>
          {compared(running?.cpu_limit, value.cpu_limit, (limit) =>
            limit === 0 ? (
              t("common.unlimited")
            ) : (
              <Trans
                i18nKey="serverReview.cores"
                t={t}
                components={{ valueCpuLimit: <>{limit}</> }}
              />
            ),
          )}
        </DetailItem>
        <DetailItem
          label={t("common.memory")}
          change={changes?.fields.memory_mb}
        >
          {compared(running?.memory_mb, value.memory_mb, (mb) =>
            formatBytes(mb * BYTES_PER_MEBIBYTE),
          )}
        </DetailItem>
        <DetailItem label={t("common.disk")} change={changes?.fields.disk_mb}>
          {compared(running?.disk_mb, value.disk_mb, (mb) =>
            mb === 0
              ? t("common.unlimited")
              : formatBytes(mb * BYTES_PER_MEBIBYTE),
          )}
        </DetailItem>
        <DetailItem label={t("common.ports")} change={changes?.fields.ports}>
          {compared(
            running?.ports,
            value.ports,
            (ports) => (
              <PortGroups
                ports={ports.map((port) => ({
                  address: port.bind_ip,
                  port: port.host_port,
                  targetPort: port.container_port,
                  protocol: port.protocol,
                  description:
                    portDescriptions?.[
                      `${port.container_port}/${port.protocol}`
                    ],
                }))}
              />
            ),
            sameBindings,
          )}
        </DetailItem>
        {!!pendingSparkPorts?.length && (
          <DetailItem
            label={t("serverReview.willAddPortsToSpark", {
              spark: gameAddressSpark,
            })}
          >
            <PortGroups
              ports={pendingSparkPorts.map((p) => ({
                address: p.bind_ip,
                port: p.host_port,
                protocol: p.protocol,
              }))}
            />
          </DetailItem>
        )}
        {Object.entries(value.variables).map(([name, content]) => (
          <DetailItem
            key={name}
            label={<>{name}</>}
            change={changes?.variables[name]}
          >
            {variableTypes?.[name] === "boolean" &&
            (content === "0" || content === "1") ? (
              <ToggleSwitch
                aria-label={name}
                checked={content === "1"}
                disabled
              />
            ) : (
              content || "(empty)"
            )}
          </DetailItem>
        ))}
      </DetailsList>
      {notice && <p className="field-help">{notice}</p>}
    </>
  );
}
