import { Capability } from "../../contracts/capabilities";
import { SquareCheck, SquareMinus, SquareX } from "lucide-react";
import { useTranslation, Trans } from "react-i18next";
import type { Spark } from "../../api/sparks";
import "./spark-features.css";

const featureTranslationKeys = {
  [Capability.SteamCMD]: "sparkFeatures.steamInstaller",
  [Capability.SteamCMDWindows]: "sparkFeatures.steamWindowsInstaller",
  [Capability.FileContentSearch]: "sparkFeatures.fileContentSearch",
  [Capability.FileSearch]: "sparkFeatures.fileSearch",
  [Capability.RecursivePermissions]: "sparkFeatures.recursivePermissions",
  [Capability.TypedDelete]: "sparkFeatures.typedDelete",
  [Capability.DiskUsage]: "sparkFeatures.diskUsage",
  [Capability.FileCopy]: "sparkFeatures.fileCopy",
  [Capability.FileChecksum]: "sparkFeatures.fileChecksum",
  [Capability.ArchiveBrowse]: "sparkFeatures.archiveBrowse",
  [Capability.ArchiveProgress]: "sparkFeatures.archiveProgress",
  [Capability.ExtractConflicts]: "sparkFeatures.extractConflicts",
  [Capability.GameRegistration]: "sparkFeatures.gameRegistration",
  [Capability.GameStateLists]: "sparkFeatures.gameStateLists",
  [Capability.Diagnostics]: "sparkFeatures.diagnostics",
  [Capability.GameEvents]: "sparkFeatures.gameEvents",
  [Capability.FilePermissions]: "sparkFeatures.filePermissions",
  [Capability.SelfReinstall]: "sparkFeatures.selfReinstall",
  [Capability.GameMedia]: "sparkFeatures.gameMedia",
  [Capability.GameIntegration]: "sparkFeatures.gameIntegration",
  [Capability.Prune]: "sparkFeatures.resourceCleanup",
  [Capability.Configure]: "sparkFeatures.serverConfiguration",
  [Capability.Lifecycle]: "sparkFeatures.serverControls",
  [Capability.RestartPolicy]: "sparkFeatures.restartPolicies",
  [Capability.Files]: "sparkFeatures.fileManagement",
  [Capability.FileTransfer]: "sparkFeatures.fileUploadsAndDownloads",
  [Capability.FileArchive]: "sparkFeatures.archiveCreationAndExtraction",
  [Capability.ArchiveFormats]: "sparkFeatures.additionalArchiveFormats",
  [Capability.Backups]: "sparkFeatures.localBackups",
  [Capability.RemoteBackups]: "sparkFeatures.remoteBackupRestore",
  [Capability.Metrics]: "sparkFeatures.resourceMonitoring",
  [Capability.Console]: "sparkFeatures.liveConsole",
  [Capability.LogAlerts]: "sparkFeatures.logAlerts",
  [Capability.CrashRecords]: "sparkFeatures.crashRecords",
  [Capability.DiskQuota]: "sparkFeatures.diskQuotas",
  [Capability.Jobs]: "sparkFeatures.serverJobs",
  [Capability.Reinstall]: "sparkFeatures.serverUpdateAndReinstall",
  [Capability.SelfUpdate]: "sparkFeatures.remoteSparkUpdates",
} as const satisfies Record<Capability, string>;

export function SparkFeatures({ spark }: { spark: Spark }) {
  const { t } = useTranslation();
  const features = spark.capabilities ?? [];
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
