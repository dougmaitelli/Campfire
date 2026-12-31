import { Trans, useTranslation } from "react-i18next";
import type { Ember } from "../../api/embers";
import type { ServerConfiguration, ServerPort } from "../../api/servers";
import type { PortAllocation } from "../../api/sparks";
import { ResourceLimits } from "../../config/policies";
import type {
  ConfigurationChange,
  ServerConfigurationChanges,
} from "../../utils/serverConfigurationChanges";
import {
  blankPort,
  changePortTarget,
  hostAvailable,
  parsePortTarget,
  portTargetText,
  type portMappingError,
  type PortRow,
} from "../../utils/serverDefaults";
import { CPUField } from "../forms/CPUField";
import { DataAmountField } from "../forms/DataAmountField";
import { EditableCombobox } from "../forms/EditableCombobox";
import { EditableList } from "../forms/EditableList";
import { Fieldset } from "../forms/Fieldset";
import { FormField } from "../forms/FormField";
import { Select } from "../forms/Select";
import { ChangeIndicator } from "../status/ChangeIndicator";

type Limits = Pick<ServerConfiguration, "cpu_limit" | "memory_mb" | "disk_mb">;
type DeclaredPorts = NonNullable<Ember["required_ports"]>;

interface ServerResourcesStepProps {
  value: Limits & { ports: PortRow[] };
  disabled: boolean;
  sparkName: string | undefined;
  declared: DeclaredPorts;
  emberSchema: number | undefined;
  allocations: PortAllocation[];
  changes?:
    | Pick<ServerConfigurationChanges["fields"], keyof Limits | "ports">
    | undefined;
  portIssue: ReturnType<typeof portMappingError>;
  portError: string | null;
  getPortOptions: (
    port: PortRow,
    index: number,
  ) => {
    declaration: DeclaredPorts[number] | undefined;
    used: ServerPort[];
    newBinds: string[];
    targetChange: ConfigurationChange | undefined;
    hostChange: ConfigurationChange | undefined;
  };
  onLimitsChange: (changes: Partial<Limits>) => void;
  onPortsChange: (ports: PortRow[]) => void;
}

export function ServerResourcesStep({
  value,
  disabled,
  sparkName,
  declared,
  emberSchema,
  allocations,
  changes,
  portIssue,
  portError,
  getPortOptions,
  onLimitsChange,
  onPortsChange,
}: ServerResourcesStepProps) {
  const { t } = useTranslation();
  const primary = declared.find((p) => p.primary);
  const mapped = value.ports.filter((p) => p.host_port && p.container_port);
  const primaryMapped =
    primary &&
    mapped.some(
      (p) =>
        p.container_port === primary.container &&
        p.protocol === primary.protocol,
    );
  const useFirstMapping =
    mapped.length > 0 && (emberSchema === 1 || !primaryMapped);
  const effectivePort = useFirstMapping
    ? mapped[0]?.container_port
    : (primary?.container ?? declared[0]?.container);
  const portSource = useFirstMapping
    ? primary && !primaryMapped
      ? t("serverDrawer.unmappedPrimarySource", {
          primary: `${primary.container}/${primary.protocol}`,
        })
      : t("serverDrawer.mappedPortSource")
    : t(
        primary
          ? "serverDrawer.primaryPortSource"
          : "serverDrawer.declaredPortSource",
      );
  const label = (p: DeclaredPorts[number]) =>
    [p.description, p.primary && t("serverDrawer.primaryPortSource")]
      .filter(Boolean)
      .join(" · ");

  return (
    <Fieldset className="form-stack page-inset" disabled={disabled}>
      <p className="field-help">
        <Trans
          i18nKey="serverDrawer.reserveCapacityOnSetTheResourcesAllocatedToThisServer"
          t={t}
          components={{
            sparkNameThe: (
              <>{sparkName ?? t("serverDrawer.theSelectedSpark")}</>
            ),
          }}
        />
      </p>
      <div className="form-grid">
        <FormField
          label={t("serverDrawer.cpuCores")}
          change={changes?.cpu_limit}
        >
          <CPUField
            id="server-cpu"
            min={ResourceLimits.ServerMinCPU}
            value={value.cpu_limit}
            onValueChange={(cpuLimit) =>
              onLimitsChange({ cpu_limit: cpuLimit })
            }
          />
        </FormField>
        <FormField label={t("common.memory")} change={changes?.memory_mb}>
          <DataAmountField
            id="server-memory"
            allowedUnits={["MiB", "GiB"]}
            unitLabel={t("common.memoryUnit")}
            min={ResourceLimits.MinMemoryMiB}
            max={ResourceLimits.MaxMemoryMiB}
            value={value.memory_mb}
            onValueChange={(memoryMB) =>
              onLimitsChange({ memory_mb: memoryMB })
            }
          />
        </FormField>
        <FormField
          label={t("common.disk")}
          change={changes?.disk_mb}
          description={t(
            "serverDrawer.use0ForUnlimitedHardLimitsRequireDiskQuotaSupport",
          )}
        >
          <DataAmountField
            id="server-disk"
            unitLabel={t("common.diskUnit")}
            min={0}
            max={ResourceLimits.MaxDiskMiB}
            value={value.disk_mb}
            onValueChange={(diskMB) => onLimitsChange({ disk_mb: diskMB })}
          />
        </FormField>
      </div>
      <h4>
        {t("serverDrawer.portMappings")}
        {changes?.ports && <ChangeIndicator change="changed" />}
      </h4>
      <p className="field-help">
        {t("serverDrawer.hostPortsMustBelongToTheSparkSAllocationRanges")}
      </p>
      {portIssue?.field === "count" && (
        <p className="field-help">{portError}</p>
      )}
      {!declared.length && (
        <p className="field-help">{t("serverDrawer.noDeclaredPorts")}</p>
      )}
      <p className="field-help">
        {effectivePort
          ? t("serverDrawer.effectivePort", {
              port: effectivePort,
              source: portSource,
            })
          : t("serverDrawer.emptyPort")}
      </p>
      <EditableList
        items={value.ports}
        maxItems={ResourceLimits.MaxPorts}
        rowLabel={(index) => `${t("serverDrawer.mapping")} ${index + 1}`}
        removeLabel={(index) =>
          t("serverDrawer.removeMapping", { index1: index + 1 })
        }
        addLabel={t("serverDrawer.addMapping")}
        onRemove={(index) =>
          onPortsChange(value.ports.filter((_, i) => i !== index))
        }
        onAdd={() => onPortsChange([...value.ports, blankPort()])}
      >
        {(port, index) => {
          const text = portTargetText(port);
          const target = parsePortTarget(text);
          const { declaration, used, newBinds, targetChange, hostChange } =
            getPortOptions(port, index);
          function changePort(changes: Partial<PortRow>) {
            onPortsChange(
              value.ports.map((row, i) =>
                i === index ? { ...row, ...changes } : row,
              ),
            );
          }
          function changeHost(selection: string) {
            if (!selection) {
              changePort({
                host_port: 0,
                bind_ip: "",
                allocateOnCreate: false,
              });
              return;
            }
            if (selection.startsWith("add:")) {
              const bindIP = selection.slice(4);
              if (declaration && newBinds.includes(bindIP))
                changePort({
                  bind_ip: bindIP,
                  host_port: declaration.container,
                  protocol: declaration.protocol,
                  allocateOnCreate: true,
                });
              return;
            }
            const [allocationIndex, hostPort] = selection
              .split(":")
              .map(Number);
            if (allocationIndex === undefined || hostPort === undefined) return;
            const allocation = allocations[allocationIndex];
            if (allocation)
              changePort({
                bind_ip: allocation.bind_ip,
                protocol: allocation.protocol,
                host_port: hostPort,
                allocateOnCreate: false,
              });
          }
          const selected = allocations.findIndex(
            (allocation) =>
              allocation.bind_ip === port.bind_ip &&
              allocation.protocol === port.protocol &&
              port.host_port >= allocation.start &&
              port.host_port <= allocation.end,
          );
          return (
            <>
              <FormField
                label={t("serverDrawer.containerPort")}
                description={[
                  declaration && label(declaration),
                  text &&
                    portIssue?.index === index &&
                    portIssue.field === "target" &&
                    t(portIssue.key),
                ]
                  .filter(Boolean)
                  .join(" · ")}
                change={targetChange}
              >
                <EditableCombobox
                  id={`mapping-target-${index}`}
                  options={declared.map((p) => ({
                    value: `${p.container}/${p.protocol}`,
                    label: label(p),
                  }))}
                  menuLabel={t("serverDrawer.showPortChoices")}
                  emptyLabel={t("serverDrawer.noPortChoices")}
                  required
                  placeholder={t("serverDrawer.choosePort")}
                  value={text}
                  onValueChange={(text) =>
                    changePort(changePortTarget(port, text))
                  }
                />
              </FormField>
              <FormField
                label={t("serverDrawer.hostPort")}
                description={
                  port.host_port > 0 &&
                  portIssue?.index === index &&
                  portIssue.field === "host"
                    ? t(portIssue.key)
                    : undefined
                }
                change={hostChange}
              >
                <Select
                  id={`mapping-allocation-${index}`}
                  required
                  disabled={!target && !port.host_port}
                  value={
                    selected >= 0
                      ? `${selected}:${port.host_port}`
                      : port.allocateOnCreate
                        ? `add:${port.bind_ip}`
                        : ""
                  }
                  onValueChange={changeHost}
                >
                  <option value="">{t("serverDrawer.selectHostPort")}</option>
                  {newBinds.map((ip) => (
                    <option key={`add:${ip}`} value={`add:${ip}`}>
                      {t("serverDrawer.addPortToSpark", {
                        ip,
                        port: declaration?.container,
                        protocol: declaration?.protocol.toUpperCase(),
                      })}
                    </option>
                  ))}
                  {allocations.flatMap((entry, i) =>
                    target?.protocol && entry.protocol !== target.protocol
                      ? []
                      : Array.from(
                          { length: entry.end - entry.start + 1 },
                          (_, offset) => {
                            const hostPort = entry.start + offset;
                            return (
                              <option
                                key={`${i}:${hostPort}`}
                                value={`${i}:${hostPort}`}
                                disabled={!hostAvailable(entry, hostPort, used)}
                              >
                                {entry.bind_ip} · {hostPort} /{" "}
                                {entry.protocol.toUpperCase()}
                              </option>
                            );
                          },
                        ),
                  )}
                </Select>
              </FormField>
            </>
          );
        }}
      </EditableList>
    </Fieldset>
  );
}
