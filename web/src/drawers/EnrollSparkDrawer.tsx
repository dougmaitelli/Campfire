import i18n, { formattingLocale } from "../i18n";
import { useTranslation, Trans } from "react-i18next";
import { FormField } from "../components/forms/FormField";
import { Button } from "../components/forms/Button";
import { InlineMessage } from "../components/status/InlineMessage";
import { Textarea } from "../components/forms/Textarea";
import { TextInput } from "../components/forms/TextInput";
import { useEffect, useRef, useState } from "react";
import { createSparkEnrollment } from "../api/sparks";
import type { Spark, SparkEnrollment } from "../api/sparks";
import { Drawer } from "../components/layout/Drawer";
import { SparkConnectionState } from "../components/sparks/SparkConnectionState";
import {
  sparkInstallCommand,
  validAgentAddress,
  validCAFile,
} from "../components/sparks/installCommand";

export function EnrollSparkDrawer({
  spark,
  onClose,
  reEnrollment = false,
}: {
  spark: Spark;
  onClose: () => void;
  reEnrollment?: boolean;
}) {
  const { t } = useTranslation();
  const [enrollment, setEnrollment] = useState<SparkEnrollment | null>(null);
  const [busy, setBusy] = useState(!spark.disabled);
  const [error, setError] = useState<string | null>(null);
  const [panel, setPanel] = useState(
    `https://${window.location.hostname}:8443`,
  );
  const [caFile, setCAFile] = useState("");
  const [copyStatus, setCopyStatus] = useState<"copied" | "manual" | null>(
    null,
  );
  const commandField = useRef<HTMLTextAreaElement>(null);
  const started = useRef(false);
  const pending = useRef(false);
  const panelEdited = useRef(false);

  function acceptEnrollment(value: SparkEnrollment) {
    setEnrollment(value);
    if (!panelEdited.current && value.agent_url) setPanel(value.agent_url);
    if (value.server_ca) setCAFile("");
  }
  useEffect(() => {
    if (started.current || spark.disabled) return;
    started.current = true;
    pending.current = true;
    void createSparkEnrollment(spark.id)
      .then(acceptEnrollment)
      .catch((cause: unknown) =>
        setError(
          cause instanceof Error
            ? cause.message
            : i18n.t("enrollSparkDrawer.unableToCreateEnrollmentToken"),
        ),
      )
      .finally(() => {
        pending.current = false;
        setBusy(false);
      });
  }, [spark.id, spark.disabled]);
  const validPanel = validAgentAddress(panel);
  const validFile = validCAFile(caFile);
  const command = enrollment
    ? sparkInstallCommand(panel, enrollment.token, caFile, enrollment.server_ca)
    : "";

  async function copyCommand() {
    const field = commandField.current;
    if (!field) return;
    try {
      await navigator.clipboard.writeText(command);
      if (field.isConnected && field.value === command) setCopyStatus("copied");
    } catch {
      if (!field.isConnected || field.value !== command) return;
      field.focus();
      field.select();
      setCopyStatus("manual");
    }
  }
  async function generate() {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    setError(null);
    setCopyStatus(null);
    setEnrollment(null);
    try {
      acceptEnrollment(await createSparkEnrollment(spark.id));
    } catch (cause) {
      setError(
        cause instanceof Error
          ? cause.message
          : i18n.t("enrollSparkDrawer.unableToCreateEnrollmentToken"),
      );
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return (
    <Drawer
      title={
        <>
          <span>
            {t(
              reEnrollment
                ? "enrollSparkDrawer.reEnrollTitle"
                : "enrollSparkDrawer.installTitle",
              { name: spark.name },
            )}
          </span>
          <SparkConnectionState
            connected={spark.connected}
            version={spark.agent_version}
          />
        </>
      }
      description={t(
        "enrollSparkDrawer.runOneCommandOnTheGameHostToInstallAnd",
      )}
      busy={busy}
      onClose={onClose}
      footerLeft={
        <Button
          type="button"

          disabled={busy}
          onClick={onClose}
        >
          {t("common.close")}
        </Button>
      }
      footerRight={
        <Button
          type="button"
          variant="primary"
          disabled={busy || spark.disabled}
          onClick={() => {
            void generate();
          }}
          loading={busy}
          loadingLabel={t("enrollSparkDrawer.generating")}
        >
          {enrollment
            ? t("enrollSparkDrawer.generateNewCommand")
            : t("enrollSparkDrawer.generateCommand")}
        </Button>
      }
    >
      <div className="panel-content form-stack page-inset">
        {reEnrollment && (
          <InlineMessage tone="warning">
            {t(
              "enrollSparkDrawer.runningThisCommandReplacesTheExistingSparkCredentialsAndBriefly",
            )}
          </InlineMessage>
        )}
        {error && <InlineMessage role="alert">{error}</InlineMessage>}
        {spark.disabled && (
          <InlineMessage tone="info">
            {t(
              "enrollSparkDrawer.enableThisSparkBeforeGeneratingAnInstallationCommand",
            )}
          </InlineMessage>
        )}
        <p>{t("enrollSparkDrawer.runThisOnALinuxAmd64OrArm64HostWith")}</p>
        <FormField
          label={t("enrollSparkDrawer.agentHTTPSAddress")}
          description={t(
            "enrollSparkDrawer.useCampfireSDedicatedAgentListenerWhichMayHaveA",
          )}
        >
          <TextInput
            type="url"
            value={panel}
            onChange={(event) => {
              panelEdited.current = true;
              setPanel(event.target.value);
              setCopyStatus(null);
            }}
            aria-invalid={!validPanel}
          />
        </FormField>
        {!busy && !enrollment?.server_ca && (
          <FormField
            label={t("enrollSparkDrawer.privateCAFileOptional")}
            error={!validFile && t("enrollSparkDrawer.invalidCAFile")}
            description={t(
              "enrollSparkDrawer.forAPrivateHTTPSCertificateEnterTheAbsolutePathTo",
            )}
          >
            <TextInput
              value={caFile}
              onChange={(event) => {
                setCAFile(event.target.value);
                setCopyStatus(null);
              }}
              placeholder={t("enrollSparkDrawer.etcCampfirePanelCaCrt")}
            />
          </FormField>
        )}
        {busy && (
          <p role="status">
            {t("enrollSparkDrawer.generatingInstallationCommand")}
          </p>
        )}
        {enrollment && (
          <>
            <FormField
              label={t("enrollSparkDrawer.installationCommand")}
              error={
                copyStatus === "manual"
                  ? t(
                      "enrollSparkDrawer.unableToCopySelectAndCopyTheCommandAbove",
                    )
                  : !command && validPanel && validFile
                    ? t("enrollSparkDrawer.invalidEnrollment")
                    : null
              }
            >
              <Textarea
                id="spark-install-command"
                ref={commandField}
                readOnly
                value={command}
                spellCheck={false}
              />
            </FormField>
            <Button
              type="button"
              disabled={!command}
              onClick={() => void copyCommand()}
            >
              {copyStatus === "copied"
                ? t("enrollSparkDrawer.copied")
                : t("enrollSparkDrawer.copyCommand")}
            </Button>
            {!validPanel && (
              <InlineMessage>
                {t(
                  "enrollSparkDrawer.enterAValidHTTPSAgentAddressWithoutAPath",
                )}
              </InlineMessage>
            )}
            <p>
              <Trans
                i18nKey="enrollSparkDrawer.thisCommandContainsAOneTimeEnrollmentTokenAndExpires"
                t={t}
                components={{
                  newDateEnrollment: (
                    <>
                      {new Date(enrollment.expires_at).toLocaleString(
                        formattingLocale(),
                      )}
                    </>
                  ),
                }}
              />
            </p>
            <p>
              {t(
                "enrollSparkDrawer.refreshTheSparksPageToSeeTheConnectionStatus",
              )}
            </p>
          </>
        )}
      </div>
    </Drawer>
  );
}
