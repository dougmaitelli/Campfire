import { Capability } from "../../contracts/capabilities";
import { SquareCheck, SquareMinus, SquareX } from "lucide-react";
import { useTranslation, Trans } from "react-i18next";
import type { Spark } from "../../api/sparks";
import "./spark-features.css";

// Display order follows the operator's workflow, with extensions after their base feature.
const featureTranslationKeys = {
  // Update and diagnose the Spark before configuring the servers it runs.
  [Capability.SelfUpdate]: "sparkFeatures.sparkUpdateAndReinstall",
  [Capability.Diagnostics]: "sparkFeatures.diagnostics",
  // Configure and run a server.
  [Capability.Configure]: "sparkFeatures.serverConfiguration",
  [Capability.SteamCMD]: "sparkFeatures.steamInstaller",
  [Capability.Reinstall]: "sparkFeatures.serverUpdateAndReinstall",
  [Capability.Lifecycle]: "sparkFeatures.serverControls",
  [Capability.RestartPolicy]: "sparkFeatures.restartPolicies",
  [Capability.Jobs]: "sparkFeatures.serverJobs",
  [Capability.Console]: "sparkFeatures.liveConsole",
  // Manage data and recover it.
  [Capability.Files]: "sparkFeatures.fileManagement",
  [Capability.DiskQuota]: "sparkFeatures.diskQuotas",
  [Capability.Backups]: "sparkFeatures.localBackups",
  [Capability.RemoteBackups]: "sparkFeatures.remoteBackupRestore",
  // Observe the server and game.
  [Capability.Metrics]: "sparkFeatures.resourceMonitoring",
  [Capability.LogAlerts]: "sparkFeatures.logAlerts",
  [Capability.CrashRecords]: "sparkFeatures.crashRecords",
  [Capability.GameIntegration]: "sparkFeatures.gameIntegration",
  // Clean up unused host resources.
  [Capability.Prune]: "sparkFeatures.resourceCleanup",
} as const satisfies Record<Capability, string>;

const featureRank = new Map<string, number>(
  Object.keys(featureTranslationKeys).map((id, index) => [id, index]),
);

export function SparkFeatures({ spark }: { spark: Spark }) {
  const { t } = useTranslation();
  const features = [...(spark.capabilities ?? [])].sort((a, b) => {
    const last = featureRank.size;
    return (
      (featureRank.get(a.id) ?? last) - (featureRank.get(b.id) ?? last) ||
      a.id.localeCompare(b.id)
    );
  });
  const supportedCount = features.filter(
    (feature) => feature.state === "available",
  ).length;
  return (
    <section
      className="spark-features"
      aria-label={t("sparkFeatures.sparkFeatures")}
    >
      <h3>
        <Trans
          i18nKey="sparkFeatures.features"
          t={t}
          components={{
            sparkConnectedAvailable: (
              <>
                {spark.connected
                  ? ` (${supportedCount}/${features.length})`
                  : ""}
              </>
            ),
          }}
        />
      </h3>
      <p className="field-help">
        {spark.connected
          ? t("sparkFeatures.sparkWireProtocol", {
              sparkAgentVersion:
                spark.agent_version ?? t("sparkFeatures.unknownVersion"),
              sparkProtocol: spark.protocol ?? t("common.unknown"),
            })
          : t("sparkFeatures.connectThisSparkToCheckFeatureAvailability")}
      </p>
      {spark.simulated && (
        <p className="field-help">{t("sparkFeatures.simulatedExtraction")}</p>
      )}
      <ul className="spark-feature-checklist">
        {features.map(({ id, state, supported_version, latest_version }) => {
          const label = Object.hasOwn(featureTranslationKeys, id)
            ? t(featureTranslationKeys[id as Capability])
            : id;
          return (
            <li
              key={id}
              className={`spark-feature spark-feature-${state}`}
              title={id}
            >
              {state === "available" ? (
                <SquareCheck aria-hidden="true" />
              ) : state === "unavailable" ? (
                <SquareX aria-hidden="true" />
              ) : (
                <SquareMinus aria-hidden="true" />
              )}
              <span>{label}</span>
              <span className="spark-feature-state">
                {state === "unknown"
                  ? t("common.unknown")
                  : state === "available"
                    ? t("sparkFeatures.available")
                    : state === "outdated"
                      ? t("sparkFeatures.olderVersion", {
                          older: supported_version,
                          version: latest_version,
                        })
                      : t("common.unavailable")}
              </span>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
