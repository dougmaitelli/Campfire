import i18n from "../i18n";
import { useTranslation } from "react-i18next";
import { ResourceLink } from "../components/navigation/ResourceLink";
import { ButtonLink } from "../components/forms/Button";
import { NavigationIcon } from "../components/navigation/NavigationIcon";
import { useResourceLinks } from "../routing/useResourceLinks";
import { useCallback } from "react";
import { apiFetch, readJSON } from "../api/client";
import { isServer } from "../api/servers";
import { ServerReview } from "../components/servers/ServerReview";
import { serverStatus } from "../api/runtime";
import { InlineMessage } from "../components/status/InlineMessage";
import { formatErrorMessage } from "../utils/errors";
import { canPerformServer } from "../permissions";
import {
  ResourceDetailsDrawer,
  type DetailViewProps,
} from "./ResourceDetailsDrawer";

import { useResourceDetails } from "../hooks/useResourceDetails";

type Props = DetailViewProps & { id: string };

export function ServerDetailsDrawer({ id, ...props }: Props) {
  const { t } = useTranslation();
  const links = useResourceLinks();
  const loadDetails = useCallback(
    async (signal: AbortSignal) => {
      const value = await readJSON(
        await apiFetch(`/api/v1/servers/${encodeURIComponent(id)}`, { signal }),
      );
      if (!isServer(value))
        throw new Error(
          i18n.t("serverDetailsDrawer.unexpectedServerDetailsResponse"),
        );
      const runtime = await serverStatus(id, signal).catch(() => undefined);
      return { ...value, runtime };
    },
    [id],
  );
  const { data: server, error } = useResourceDetails(loadDetails, {
    onMissing: props.onClose,
  });
  return (
    <ResourceDetailsDrawer
      {...props}
      description={t("serverDetailsDrawer.serverDetailsAndConfiguration")}
      editLabel={t("serverDetailsDrawer.editServer")}
      loading={!server && !error}
      error={error}
      editDisabled={!server || !!props.editDisabled}
      deleteDisabled={!server || !!props.deleteDisabled}
      headingActions={
        server &&
        canPerformServer(server, "readConsole") && (
          <ButtonLink
            variant="primary"
            href={`#servers/${encodeURIComponent(server.id)}/console`}
            iconOnly
            aria-label={t("serversPage.openConsole", {
              serverName: server.name,
            })}
            title={t("serversPage.console")}
            onClick={(event) => {
              if (
                event.button === 0 &&
                !event.metaKey &&
                !event.ctrlKey &&
                !event.shiftKey &&
                !event.altKey
              )
                props.onClose();
            }}
          >
            <NavigationIcon name="terminal" />
          </ButtonLink>
        )
      }
    >
      {server && (
        <>
          <ServerReview
            value={server}
            gameAddressDefault={server.game_address_default}
            gameAddressPort={server.game_address_port}
            gameAddressSpark={server.spark_name}
            portDescriptions={server.port_descriptions}
            variableTypes={server.variable_types}
            name={server.name}
            sparkName={
              <ResourceLink href={links.spark(server.spark_id)}>
                {server.spark_name}
              </ResourceLink>
            }
            emberName={
              <ResourceLink href={links.ember(server.ember_id)}>
                {server.ember_name}
              </ResourceLink>
            }
            notice=""
          />
          {server.runtime?.disk_quota_error_code && (
            <InlineMessage tone="info">
              {formatErrorMessage(
                server.runtime.disk_quota_error ??
                  i18n.t(
                    "serverDetailsDrawer.diskQuotaEnforcementIsUnavailableOnThisSpark",
                  ),
              )}
            </InlineMessage>
          )}
        </>
      )}
    </ResourceDetailsDrawer>
  );
}
