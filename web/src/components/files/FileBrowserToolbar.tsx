import { useRef } from "react";
import { Trans, useTranslation } from "react-i18next";
import { Permission } from "../../api/permissions";
import { Button } from "../forms/Button";
import { DetailsList, DetailItem } from "../layout/DetailsList";
import { NavigationIcon } from "../navigation/NavigationIcon";

export function FileSFTPAccess({ serverID }: { serverID: string }) {
  const { t } = useTranslation();
  return (
    <details className="file-sftp">
      <summary>{t("serverFileBrowser.sftpAccess")}</summary>
      <div className="file-sftp-content">
        <p>
          {t("serverFileBrowser.connectWithAnSFTPClientUsingTheAddressAndPort")}
        </p>
        <DetailsList>
          <DetailItem label={t("serverFileBrowser.username")}>
            <code>{serverID}</code>
          </DetailItem>
          <DetailItem label={t("serverFileBrowser.password")}>
            {t("serverFileBrowser.yourPersonalAPIToken")}
          </DetailItem>
          <DetailItem label={t("profile.keyLogin")}>
            {t("profile.keyUsername", { server: serverID })}
          </DetailItem>
        </DetailsList>
        <p>
          <Trans
            i18nKey="serverFileBrowser.createATokenFromInYourAccountMenuWithAnd"
            t={t}
            components={{
              strong: <strong>{t("serverFileBrowser.apiKeys")}</strong>,
              code: <code>{Permission.ServerView}</code>,
              code2: <code>{Permission.ServerFilesRead}</code>,
            }}
          />
        </p>
      </div>
    </details>
  );
}

export function FileBrowserToolbar({
  disabled,
  hasUploadLimit,
  onCreate,
  onUpload,
}: {
  disabled: boolean;
  hasUploadLimit: boolean;
  onCreate: (kind: "file" | "folder") => void;
  onUpload: (files: File[]) => void;
}) {
  const { t } = useTranslation();
  const uploadInput = useRef<HTMLInputElement | null>(null);
  const uploadDisabled = disabled || !hasUploadLimit;
  return (
    <div className="file-toolbar">
      <Button
        type="button"
        variant="primary"
        aria-label={t("serverFileBrowser.uploadFiles")}
        title={t("serverFileBrowser.uploadFiles")}
        disabled={uploadDisabled}
        onClick={() => uploadInput.current?.click()}
      >
        <NavigationIcon name="upload" />
        <span className="file-toolbar-label">
          {t("serverFileBrowser.uploadFiles")}
        </span>
      </Button>
      <Button
        disabled={disabled}
        aria-label={t("serverFileBrowser.createFile")}
        title={t("serverFileBrowser.createFile")}
        onClick={() => onCreate("file")}
      >
        <NavigationIcon name="file-plus" />
        <span className="file-toolbar-label">
          {t("serverFileBrowser.createFile")}
        </span>
      </Button>
      <Button
        disabled={disabled}
        aria-label={t("serverFileBrowser.createFolder")}
        title={t("serverFileBrowser.createFolder")}
        onClick={() => onCreate("folder")}
      >
        <NavigationIcon name="folder-plus" />
        <span className="file-toolbar-label">
          {t("serverFileBrowser.createFolder")}
        </span>
      </Button>
      <input
        ref={uploadInput}
        hidden
        type="file"
        multiple
        disabled={uploadDisabled}
        aria-label={t("serverFileBrowser.uploadFiles")}
        onChange={(event) => {
          const files = Array.from(event.target.files ?? []);
          event.target.value = "";
          onUpload(files);
        }}
      />
    </div>
  );
}
