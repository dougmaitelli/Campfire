import type { GameAddressContext } from "./GameAddressReading";
import { VariableType } from "../../contracts/domains";
import { useTranslation, Trans } from "react-i18next";
import { ResourceLink } from "../navigation/ResourceLink";
import { useResourceLinks } from "../../routing/useResourceLinks";
import { InlineMessage } from "../status/InlineMessage";
import { formatUserLabel } from "../../utils/formatUserLabel";
import type { ServerConfiguration, ServerPort } from "../../api/servers";
import type { Ember } from "../../api/embers";
import { ServerReview } from "./ServerReview";
import { useAuthentication } from "../../hooks/useAuthentication";
import { type AccessGrant, type User } from "../../api/access";
import { AccessGrantLabel } from "../forms/AccessGrantLabel";
import type { ServerConfigurationChanges } from "../../utils/serverConfigurationChanges";

interface Props {
  value: ServerConfiguration;
  pendingPorts: ServerPort[];
  changes: ServerConfigurationChanges | undefined;
  applyRevision: boolean;
  emberManagedChanges: number;
  ember: Ember | undefined;
  sparkName: string | undefined;
  accessOnly: boolean;
  access: { owner: User | null | undefined; grants: AccessGrant[] } | null;
  copyFiles: boolean;
  fromBackup: boolean;
  existing: boolean;
  gameAddress: GameAddressContext;
}

export function ServerReviewStep({
  value,
  pendingPorts,
  changes,
  applyRevision,
  emberManagedChanges,
  ember,
  sparkName,
  accessOnly,
  access,
  copyFiles,
  fromBackup,
  existing,
  gameAddress,
}: Props) {
  const { t } = useTranslation();
  const links = useResourceLinks();
  const session = useAuthentication().session;
  const owner = access?.owner;
  return (
    <div className="form-stack page-inset">
      {applyRevision && (
        <>
          <InlineMessage tone="info">
            {t("emberUpdate.applyOnRestart")}
          </InlineMessage>
          {emberManagedChanges > 0 && (
            <InlineMessage tone="info">
              {t("emberUpdate.managedChanges", {
                count: emberManagedChanges,
              })}
            </InlineMessage>
          )}
          <p>
            <Trans
              i18nKey="serverDrawer.startupWorkingDirectoryRuntimeUser"
              t={t}
              components={{
                code: (
                  <code>
                    {ember?.startup_commands?.[value.startup_command ?? ""] ??
                      ember?.startup}
                  </code>
                ),
                br: <br />,
                emberWorkDir: <>{ember?.work_dir}</>,
                br2: <br />,
                emberUser: <>{ember?.user}</>,
              }}
            />
          </p>
        </>
      )}
      {!accessOnly && (
        <ServerReview
          gameAddressDefault={gameAddress.host}
          gameAddressPort={gameAddress.port}
          gameAddressSpark={gameAddress.spark}
          value={value}
          pendingSparkPorts={pendingPorts}
          changes={changes}
          variableTypes={Object.fromEntries(
            (ember?.variables ?? []).map((variable) => [
              variable.name,
              variable.validation?.type ?? VariableType.String,
            ]),
          )}
          portDescriptions={Object.fromEntries(
            (ember?.required_ports ?? []).map((port) => [
              `${port.container}/${port.protocol}`,
              port.description ?? "",
            ]),
          )}
          sparkName={
            <ResourceLink href={links.spark(value.spark_id)}>
              {sparkName ?? ""}
            </ResourceLink>
          }
          emberName={
            <ResourceLink href={links.ember(value.ember_id)}>
              {ember?.name ?? ""}
            </ResourceLink>
          }
          notice={
            copyFiles
              ? t("serverCopy.reviewFiles")
              : fromBackup
                ? t("backupImports.restoreNotice")
                : applyRevision
                  ? t(
                      "serverDrawer.applyingUpdatesTheServerSEmberRevisionAndSavedConfiguration",
                    )
                  : existing
                    ? t(
                        "serverDrawer.savingKeepsTheServerInItsCurrentStateIncludingWhen",
                      )
                    : undefined
          }
        />
      )}
      {access && (
        <>
          <h4>{t("serverDrawer.access")}</h4>
          <p>
            <Trans
              i18nKey="serverDrawer.owner2"
              t={t}
              components={{
                resourceLink: (
                  <ResourceLink href={owner ? links.user(owner.id) : undefined}>
                    {owner
                      ? formatUserLabel(owner)
                      : (session?.username ??
                        t("serverDrawer.administratorManaged"))}
                  </ResourceLink>
                ),
              }}
            />
          </p>
          {access.grants.length ? (
            <ul>
              {access.grants.map((grant) => (
                <li
                  key={
                    grant.role_id === null
                      ? grant.username
                      : `role:${grant.role_id}`
                  }
                >
                  <AccessGrantLabel grant={grant} />
                </li>
              ))}
            </ul>
          ) : (
            <p className="field-help">
              {t("serverDrawer.noAccessGrantsAssigned")}
            </p>
          )}
        </>
      )}
    </div>
  );
}
