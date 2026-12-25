import "../../drawers/server-drawer.css";
import { useTranslation } from "react-i18next";
import { ServerVariableField } from "./ServerVariableField";
import { InlineMessage } from "../status/InlineMessage";
import type { ServerConfiguration } from "../../api/servers";
import type { Ember } from "../../api/embers";
import type { ServerConfigurationChanges } from "../../utils/serverConfigurationChanges";

interface Props {
  visibleVariables: NonNullable<Ember["variables"]>;
  managedChanges: number;
  changes: ServerConfigurationChanges["variables"] | undefined;
  runtimeRestricted: boolean;
  variables: ServerConfiguration["variables"];
  onChange: (variables: ServerConfiguration["variables"]) => void;
}

export function ServerVariablesStep({
  visibleVariables,
  managedChanges,
  changes,
  runtimeRestricted,
  variables,
  onChange,
}: Props) {
  const { t } = useTranslation();
  return (
    <div className="server-variable-fields page-inset">
      {managedChanges > 0 && (
        <InlineMessage tone="info">
          {t("emberUpdate.managedChanges", {
            count: managedChanges,
          })}
        </InlineMessage>
      )}
      {visibleVariables.map((variable) => (
        <ServerVariableField
          key={variable.name}
          variable={variable}
          change={changes?.[variable.name]}
          disabled={runtimeRestricted}
          value={variables[variable.name] ?? variable.default}
          onChange={(next) => onChange({ ...variables, [variable.name]: next })}
        />
      ))}
    </div>
  );
}
