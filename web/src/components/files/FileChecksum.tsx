import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { manageFiles } from "../../api/files";
import { FileOperation } from "../../contracts/domains";
import { BaseDialog } from "../layout/BaseDialog";
import { CopyableText } from "../forms/CopyableText";
import { FormField } from "../forms/FormField";
import { TextInput } from "../forms/TextInput";
import { Button } from "../forms/Button";
import { InlineMessage } from "../status/InlineMessage";

export function FileChecksum({
  serverID,
  path,
  onClose,
}: {
  serverID: string;
  path: string;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [digest, setDigest] = useState("");
  const [expected, setExpected] = useState("");
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    void manageFiles(
      serverID,
      { operation: FileOperation.Checksum, path },
      controller.signal,
    )
      .then((result) => {
        if (!controller.signal.aborted) {
          if (!result.sha256) throw new Error(t("fileChecksum.failed"));
          setDigest(result.sha256);
        }
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted)
          setError(
            cause instanceof Error ? cause.message : t("fileChecksum.failed"),
          );
      });
    return () => controller.abort();
  }, [serverID, path, attempt, t]);
  const value = expected.trim().toLowerCase();
  const valid = /^[a-f0-9]{64}$/.test(value);
  return (
    <BaseDialog
      portal
      busy={false}
      onClose={onClose}
      heading={t("fileChecksum.title", { name: path.split("/").at(-1) })}
      className="confirm-dialog"
      initialFocus="button"
    >
      <div className="form-stack">
        {error ? (
          <>
            <InlineMessage role="alert">{error}</InlineMessage>
            <Button
              onClick={() => {
                setError("");
                setAttempt((a) => a + 1);
              }}
            >
              {t("common.retry")}
            </Button>
          </>
        ) : digest ? (
          <div>
            <strong>{t("fileChecksum.algorithm")}</strong>
            <br />
            <CopyableText
              value={digest}
              copyLabel={t("fileChecksum.copy")}
              copiedLabel={t("fileChecksum.copied")}
              failedLabel={t("fileChecksum.copyFailed")}
            >
              <code>{digest}</code>
            </CopyableText>
          </div>
        ) : (
          <p role="status">{t("fileChecksum.calculating")}</p>
        )}
        <FormField label={t("fileChecksum.expected")}>
          <TextInput
            value={expected}
            onChange={(e) => setExpected(e.target.value)}
            spellCheck={false}
            autoComplete="off"
            aria-invalid={!!value && !valid}
          />
        </FormField>
        <div role="status">
          {value &&
            (!valid
              ? t("fileChecksum.invalid")
              : digest
                ? digest === value
                  ? t("fileChecksum.match")
                  : t("fileChecksum.mismatch")
                : null)}
        </div>
      </div>
    </BaseDialog>
  );
}
