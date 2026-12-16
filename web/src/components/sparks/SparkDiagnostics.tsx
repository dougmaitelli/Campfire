import { formattingLocale } from "../../i18n";
import { lazy, Suspense, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { APIError, API_READ_TIMEOUT_MS } from "../../api/client";
import { readDiagnostics, type Diagnostics } from "../../api/fleetHistory";
import { formatBytes } from "../../utils/formatBytes";
import { ResourceMeter } from "../metrics/ResourceMeter";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { InlineMessage } from "../status/InlineMessage";

const SparkLogTerminal = lazy(() =>
  import("./SparkLogTerminal").then((m) => ({ default: m.SparkLogTerminal })),
);
export function SparkDiagnostics({
  id,
  canStream,
}: {
  id: string;
  canStream: boolean;
}) {
  const { t } = useTranslation();
  const [sample, setSample] = useState<
    | { id: string; data: Diagnostics }
    | { id: string; error: string; denied: boolean }
  >();
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      try {
        const data = await readDiagnostics(
          id,
          AbortSignal.any([
            controller.signal,
            AbortSignal.timeout(API_READ_TIMEOUT_MS),
          ]),
        );
        if (!controller.signal.aborted) setSample({ id, data });
      } catch (cause) {
        if (!controller.signal.aborted)
          setSample({
            id,
            denied:
              cause instanceof APIError &&
              [401, 403, 404].includes(cause.status),
            error: cause instanceof Error ? cause.message : t("fleet.failed"),
          });
      }
      if (!controller.signal.aborted)
        timer = setTimeout(() => void poll(), 5000);
    }
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [id, t]);
  const current = sample?.id === id ? sample : undefined;
  const d = current && "data" in current ? current.data : undefined;
  const logsAllowed =
    canStream &&
    !(current && "error" in current && current.denied) &&
    (!d || d.status === "connected" || d.status === "unavailable");
  const bytes = (n: number | null) =>
    n === null ? t("common.unavailable") : formatBytes(n);
  return (
    <>
      {!d ? (
        current && "error" in current ? (
          <InlineMessage role="alert">{current.error}</InlineMessage>
        ) : (
          <p className="page-inset" role="status">
            {t("common.loading")}
          </p>
        )
      ) : (
        <DetailsList>
          <DetailItem label={t("fleet.connection")}>
            {t(`fleet.status.${d.status}`)}
          </DetailItem>
          {d.protocol > 0 && (
            <DetailItem label={t("fleet.protocol")}>
              {d.protocol} · {d.version}
            </DetailItem>
          )}
          {d.status === "connected" && (
            <>
              <DetailItem label={t("fleet.observed")}>
                {new Date(d.live.clock_ms).toLocaleString(formattingLocale())}
              </DetailItem>
              <DetailItem label={t("fleet.rtt")}>
                {t("fleet.milliseconds", { value: d.round_trip_ms ?? 0 })}
              </DetailItem>
              <DetailItem label={t("fleet.offset")}>
                {t("fleet.milliseconds", {
                  value: d.clock_offset_ms ?? 0,
                })}
              </DetailItem>
              <DetailItem label={t("fleet.load")}>
                {d.live.load_1?.toFixed(2) ?? t("common.unavailable")}
                {d.live.logical_cpus && (
                  <>
                    {" "}
                    / {t("fleet.logicalCPUs", { count: d.live.logical_cpus })}
                    <ResourceMeter
                      label={t("fleet.load")}
                      used={d.live.load_1}
                      allocated={d.live.logical_cpus}
                    />
                  </>
                )}
              </DetailItem>
              <DetailItem label={t("fleet.ram")}>
                {d.live.memory_total_bytes !== null &&
                d.live.memory_free_bytes !== null &&
                d.live.memory_total_bytes >= d.live.memory_free_bytes ? (
                  <>
                    {bytes(
                      d.live.memory_total_bytes - d.live.memory_free_bytes,
                    )}{" "}
                    / {bytes(d.live.memory_total_bytes)}
                    <ResourceMeter
                      label={t("fleet.ram")}
                      used={
                        d.live.memory_total_bytes - d.live.memory_free_bytes
                      }
                      allocated={d.live.memory_total_bytes}
                    />
                  </>
                ) : (
                  t("common.unavailable")
                )}
              </DetailItem>
              <DetailItem label={t("fleet.disk")}>
                {d.live.disk_used_bytes !== undefined &&
                  d.live.disk_total_bytes !== undefined &&
                  d.live.disk_total_bytes > 0 &&
                  d.live.disk_used_bytes <= d.live.disk_total_bytes && (
                    <>
                      {t("fleet.diskUsed", {
                        used: bytes(d.live.disk_used_bytes),
                        total: bytes(d.live.disk_total_bytes),
                      })}
                      <ResourceMeter
                        label={t("fleet.disk")}
                        used={d.live.disk_used_bytes}
                        allocated={d.live.disk_total_bytes}
                      />
                    </>
                  )}
                {d.live.disk_available_bytes !== null ? (
                  <span>
                    {t("fleet.diskAvailable", {
                      value: bytes(d.live.disk_available_bytes),
                    })}
                  </span>
                ) : (
                  t("common.unavailable")
                )}
              </DetailItem>
            </>
          )}
        </DetailsList>
      )}
      <h3 className="page-inset">{t("fleet.logs")}</h3>
      {!logsAllowed ? (
        <p className="page-inset">{t("common.unavailable")}</p>
      ) : (
        <Suspense
          fallback={<p className="page-inset">{t("common.loading")}</p>}
        >
          <SparkLogTerminal key={id} id={id} />
        </Suspense>
      )}
    </>
  );
}
