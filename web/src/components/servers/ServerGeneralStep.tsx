import { type ServerWizardDraft } from "../../hooks/useServerWizardSave";
import { RestartPolicy } from "../../contracts/domains";
import { ResourceLimits } from "../../config/policies";
import { useTranslation, Trans } from "react-i18next";
import { ResourceLink } from "../navigation/ResourceLink";
import { useResourceLinks } from "../../routing/useResourceLinks";
import { FormField } from "../forms/FormField";
import { TextInput } from "../forms/TextInput";
import { CheckboxField } from "../forms/CheckboxField";
import { ToggleSwitch } from "../forms/ToggleSwitch";
import { Textarea } from "../forms/Textarea";
import { InlineMessage } from "../status/InlineMessage";
import { Select } from "../forms/Select";
import { serverNeedsEmberReview } from "../../api/servers";
import { canPerformServer } from "../../permissions";
import type { Server } from "../../api/servers";
import type { Spark } from "../../api/sparks";
import type { Ember } from "../../api/embers";
import {
  GameAddressReading,
  type GameAddressContext,
} from "./GameAddressReading";
import {
  copyPorts,
  defaultPorts,
  defaultVariables,
} from "../../utils/serverDefaults";
import { useAuthentication } from "../../hooks/useAuthentication";
import type { ServerConfigurationChanges } from "../../utils/serverConfigurationChanges";

interface Props {
  value: ServerWizardDraft;
  onChange: (value: ServerWizardDraft) => void;
  server: Server | null;
  created: boolean;
  fromBackup: boolean;
  applyRevision: boolean;
  runtimeRestricted: boolean;
  spark: Spark | undefined;
  sparkChoices: Spark[];
  servers: Server[];
  ember: Ember | undefined;
  embers: Ember[];
  changes: ServerConfigurationChanges | undefined;
  defaultRestartOnly: boolean;
  copy:
    | {
        source: Server;
        files: boolean;
        canCopyFiles: boolean;
        onFilesChange: (files: boolean) => void;
      }
    | undefined;
  gameAddress: GameAddressContext;
}

export function ServerGeneralStep({
  value,
  onChange,
  server,
  created,
  fromBackup,
  applyRevision,
  runtimeRestricted,
  spark,
  sparkChoices,
  servers,
  ember,
  embers,
  changes,
  defaultRestartOnly,
  copy,
  gameAddress,
}: Props) {
  const { t } = useTranslation();
  const links = useResourceLinks();
  const session = useAuthentication().session;
  const identityLocked = server !== null || created;
  return (
    <div className="form-stack page-inset">
      {applyRevision && (
        <InlineMessage tone="info">
          {t("emberUpdate.applyOnRestart")}
        </InlineMessage>
      )}
      {runtimeRestricted && (
        <p className="field-help">
          {t("serverDrawer.youCanEditTheNameAndDescriptionDuringAnOperation")}
        </p>
      )}
      <FormField
        label={t("common.ember")}
        description={
          applyRevision && (
            <>
              <Trans
                i18nKey="serverDrawer.theLatestDefinitionForWillBeAppliedReviewVariablesImages"
                t={t}
                components={{
                  resourceLink: (
                    <ResourceLink
                      href={server ? links.ember(server.ember_id) : undefined}
                    >
                      {server?.ember_name}
                    </ResourceLink>
                  ),
                }}
              />
            </>
          )
        }
      >
        <Select
          id="server-ember"
          required
          disabled={identityLocked || fromBackup || copy !== undefined}
          value={value.ember_id}
          onValueChange={(selectedValue) => {
            const selected = embers.find((item) => item.id === selectedValue);
            onChange({
              ...value,
              name:
                !server &&
                (!value.name.trim() ||
                  value.name ===
                    ember?.name.slice(0, ResourceLimits.NameLength))
                  ? (selected?.name.slice(0, ResourceLimits.NameLength) ?? "")
                  : value.name,
              ember_id: selectedValue,
              startup_override: undefined,
              startup_command:
                Object.keys(selected?.startup_commands ?? {}).length === 1
                  ? (Object.keys(selected?.startup_commands ?? {})[0] ?? "")
                  : "",
              image: Object.values(selected?.images ?? {})[0] ?? "",
              variables: defaultVariables(selected),
              ports: defaultPorts(spark, selected, servers),
            });
          }}
        >
          {embers.map((item) => (
            <option key={item.id} value={item.id}>
              {item.name} · {item.id.slice(-6)}
            </option>
          ))}
        </Select>
      </FormField>
      <FormField
        label={t("serverDrawer.serverName")}
        change={changes?.fields.name}
      >
        <TextInput
          id="server-name"
          required
          maxLength={ResourceLimits.NameLength}
          value={value.name}
          onChange={(event) => onChange({ ...value, name: event.target.value })}
          placeholder={t("serverDrawer.fridayMinecraft")}
        />
      </FormField>
      <FormField
        label={t("serverDrawer.descriptionOptional")}
        change={changes?.fields.description}
      >
        <Textarea
          id="server-description"
          placeholder={t("common.descriptionPlaceholder")}
          maxLength={ResourceLimits.DescriptionLength}
          value={value.description}
          onChange={(event) =>
            onChange({ ...value, description: event.target.value })
          }
        />
      </FormField>
      <FormField
        label={t("serverDrawer.publicGameAddress")}
        change={changes?.fields.game_address}
        description={t("serverDrawer.publicGameAddressHelp")}
      >
        <TextInput
          value={value.game_address ?? ""}
          maxLength={ResourceLimits.GameAddressLength}
          onChange={(event) =>
            onChange({ ...value, game_address: event.target.value })
          }
        />
      </FormField>
      <div className="field-help">
        <strong>{t("serverDrawer.resolvedGameAddress")}</strong>
        <GameAddressReading override={value.game_address} {...gameAddress} />
      </div>
      <FormField
        label={t("serverDrawer.gameIntegration")}
        change={changes?.fields.game_integration}
      >
        <ToggleSwitch
          aria-label={t("serverDrawer.gameIntegration")}
          checked={value.game_integration ?? false}
          disabled={runtimeRestricted}
          onChange={(event) =>
            onChange({
              ...value,
              game_integration: event.target.checked,
            })
          }
        />
      </FormField>
      <p className="field-help">{t("serverDrawer.gameIntegrationHelp")}</p>
      <FormField label={t("common.spark")}>
        <Select
          id="server-spark"
          required
          disabled={identityLocked}
          value={value.spark_id}
          onValueChange={(selectedValue) => {
            const selected = sparkChoices.find(
              (item) => item.id === selectedValue,
            );
            onChange({
              ...value,
              spark_id: selectedValue,
              ports: copy
                ? copyPorts(selected, copy.source.ports, servers)
                : defaultPorts(selected, ember, servers),
            });
          }}
        >
          {copy && (
            <option value="" disabled>
              {t("serverCopy.chooseSpark")}
            </option>
          )}
          {sparkChoices.map((item) => (
            <option key={item.id} value={item.id}>
              {item.name}
              {item.disabled ? " (disabled)" : ""}
              {copy && !item.connected
                ? ` (${t("sparkConnectionState.disconnected")})`
                : ""}
            </option>
          ))}
        </Select>
      </FormField>
      {copy && canPerformServer(copy.source, "copyFiles", session) && (
        <div className="form-stack form-stack-compact">
          <CheckboxField
            aria-describedby="copy-files-help"
            checked={copy.files}
            disabled={created || (!copy.files && !copy.canCopyFiles)}
            onChange={(event) => copy.onFilesChange(event.target.checked)}
          >
            {t("serverCopy.copyFiles")}
          </CheckboxField>
          <p className="field-help" id="copy-files-help">
            {t(
              copy.canCopyFiles
                ? "serverCopy.liveBackup"
                : "serverCopy.filesUnavailable",
            )}
          </p>
        </div>
      )}
      <FormField label={t("serverDrawer.image")} change={changes?.fields.image}>
        <Select
          id="server-image"
          disabled={runtimeRestricted}
          required
          value={value.image}
          onValueChange={(selectedValue) =>
            onChange({ ...value, image: selectedValue })
          }
        >
          {Object.entries(ember?.images ?? {}).map(([label, image]) => (
            <option key={label} value={image}>
              {label}
            </option>
          ))}
        </Select>
      </FormField>
      {Object.keys(ember?.startup_commands ?? {}).length > 0 && (
        <FormField
          label={t("serverDrawer.startupCommand")}
          change={changes?.fields.startup_command}
          description={t(
            "serverDrawer.chooseTheStartupOptionThisServerWillUseChangesApply",
          )}
        >
          <Select
            id="server-startup-command"
            required
            disabled={
              runtimeRestricted ||
              (serverNeedsEmberReview(server) && !applyRevision)
            }
            value={value.startup_command ?? ""}
            onValueChange={(selectedValue) =>
              onChange({
                ...value,
                startup_command: selectedValue,
                startup_override: undefined,
              })
            }
          >
            <option value="">{t("serverDrawer.selectAStartupCommand")}</option>
            {server &&
              !applyRevision &&
              value.startup_command &&
              !ember?.startup_commands?.[value.startup_command] && (
                <option value={value.startup_command}>
                  {value.startup_command} {t("serverDrawer.appliedRevision")}
                </option>
              )}
            {Object.keys(ember?.startup_commands ?? {})
              .sort()
              .map((name) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ))}
          </Select>
        </FormField>
      )}
      <FormField
        label={t("serverDrawer.customStartupCommand")}
        change={changes?.fields.startup_override}
        labelAction={{
          label: t("serverDrawer.resetStartupCommand"),
          disabled:
            runtimeRestricted ||
            (serverNeedsEmberReview(server) && !applyRevision),
          onClick: () => onChange({ ...value, startup_override: undefined }),
        }}
        description={t("serverDrawer.customStartupCommandHelp")}
      >
        <Textarea
          id="server-startup-override"
          rows={4}
          maxLength={16384}
          disabled={
            runtimeRestricted ||
            (serverNeedsEmberReview(server) && !applyRevision)
          }
          value={
            value.startup_override ??
            ember?.startup_commands?.[value.startup_command ?? ""] ??
            ember?.startup ??
            ""
          }
          onChange={(event) =>
            onChange({ ...value, startup_override: event.target.value })
          }
        />
      </FormField>
      <FormField
        label={t("restartPolicy.label")}
        description={t(
          defaultRestartOnly
            ? "restartPolicy.unsupported"
            : "restartPolicy.help",
        )}
        change={changes?.fields.restart_policy}
      >
        <Select<RestartPolicy>
          id="server-restart-policy"
          disabled={runtimeRestricted}
          value={value.restart_policy ?? RestartPolicy.UnlessStopped}
          onValueChange={(restart_policy) =>
            onChange({ ...value, restart_policy })
          }
        >
          {Object.values(RestartPolicy).map((policy) => (
            <option
              key={policy}
              value={policy}
              disabled={
                defaultRestartOnly && policy !== RestartPolicy.UnlessStopped
              }
            >
              {t(`restartPolicy.${policy}`)}
            </option>
          ))}
        </Select>
      </FormField>
    </div>
  );
}
