import i18n from "../i18n";
import "./spark-drawer.css";
import { useTranslation } from "react-i18next";
import { useCallback, useId, useState } from "react";
import { Tabs } from "../components/navigation/Tabs";
import { apiFetch, readJSON } from "../api/client";
import { isSpark, supportsCapability, type Spark } from "../api/sparks";
import { Capability } from "../contracts/capabilities";
import { SparkDiagnostics } from "../components/sparks/SparkDiagnostics";
import { SparkReview } from "../components/sparks/SparkReview";
import { SparkConnectionState } from "../components/sparks/SparkConnectionState";
import { SparkFeatures } from "../components/sparks/SparkFeatures";
import {
  ResourceDetailsDrawer,
  type DetailViewProps,
} from "./ResourceDetailsDrawer";

import { useResourceDetails } from "../hooks/useResourceDetails";
import type { ActionMenuItem } from "../components/forms/ActionMenu";

type Props = DetailViewProps & {
  id: string;
  updating?: boolean;
  detailActions?: (spark: Spark) => ActionMenuItem[];
};

export function SparkDetailsDrawer({
  id,
  updating = false,
  detailActions,
  ...props
}: Props) {
  const { t } = useTranslation();
  const base = useId();
  const [tab, setTab] = useState<"overview" | "diagnostics">("overview");
  const tabs = (["overview", "diagnostics"] as const).map((value) => ({
    value,
    label: t(`sparkDetailsDrawer.${value}`),
    id: `${base}-${value}`,
    panelID: `${base}-${value}-panel`,
  }));
  const loadDetails = useCallback(
    async (signal: AbortSignal) => {
      const value = await readJSON(
        await apiFetch(`/api/v1/sparks/${encodeURIComponent(id)}`, { signal }),
      );
      if (!isSpark(value) || !value.capabilities)
        throw new Error(
          i18n.t("sparkDetailsDrawer.unexpectedSparkDetailsResponse"),
        );
      return value;
    },
    [id],
  );
  const { data: spark, error } = useResourceDetails(loadDetails, {
    onMissing: props.onClose,
    pollIntervalMs: 5000,
  });
  return (
    <ResourceDetailsDrawer
      {...props}
      title={
        spark ? (
          <>
            <span>{spark.name}</span>
            <SparkConnectionState
              connected={spark.connected}
              version={spark.agent_version}
              updating={updating}
            />
          </>
        ) : (
          props.title
        )
      }
      description={t("sparkDetailsDrawer.sparkDetailsAndConfiguredCapacity")}
      editLabel={t("sparkDetailsDrawer.editSpark")}
      loading={!spark && !error}
      error={error}
      editDisabled={!spark || !!props.editDisabled}
      deleteDisabled={!spark || !!props.deleteDisabled}
      actions={spark ? detailActions?.(spark) : undefined}
    >
      {spark && (
        <>
          <Tabs
            label={t("sparkDetailsDrawer.tabs")}
            items={tabs}
            value={tab}
            onChange={setTab}
          />
          <div
            role="tabpanel"
            id={`${base}-overview-panel`}
            aria-labelledby={`${base}-overview`}
            hidden={tab !== "overview"}
          >
            <SparkReview
              name={spark.name}
              description={spark.description}
              disabled={spark.disabled}
              settings={spark}
              notice=""
            />
            <SparkFeatures spark={spark} />
          </div>
          <div
            role="tabpanel"
            className="spark-drawer-diagnostics"
            id={`${base}-diagnostics-panel`}
            aria-labelledby={`${base}-diagnostics`}
            hidden={tab !== "diagnostics"}
          >
            {tab === "diagnostics" && (
              <SparkDiagnostics
                key={spark.id}
                id={spark.id}
                canStream={
                  !!(
                    spark.connected &&
                    !spark.disabled &&
                    supportsCapability(spark, Capability.Diagnostics) &&
                    supportsCapability(spark, Capability.Console)
                  )
                }
              />
            )}
          </div>
        </>
      )}
    </ResourceDetailsDrawer>
  );
}
