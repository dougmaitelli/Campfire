import { useTranslation } from "react-i18next";
import { FormField } from "../forms/FormField";
import { Select } from "../forms/Select";
import { EditorText } from "./EmberEditorFields";
import type { EmberDraft } from "./emberDraft";
import { optionalValue } from "./emberDraft";

export function EmberInstallationFields({
  draft,
  onChange,
}: {
  draft: EmberDraft;
  onChange: (value: EmberDraft) => void;
}) {
  const { t } = useTranslation();
  const value = draft.definition;
  const installer = value.installer;
  function patch(next: Partial<typeof value>) {
    onChange({ ...draft, definition: { ...value, ...next } });
  }
  return (
    <div className="form-stack page-inset">
      <p className="field-help">{t("emberEditor.installerHelp")}</p>
      <FormField label={t("emberEditor.installerType")}>
        <Select<string>
          value={installer?.type ?? (installer ? "script" : "none")}
          onValueChange={(kind) =>
            onChange({
              ...draft,
              definition: optionalValue(
                value,
                "installer",
                kind === "steamcmd"
                  ? { type: "steamcmd", app_id: 0 }
                  : kind === "script"
                    ? { image: "", entrypoint: "sh", script: "" }
                    : undefined,
              ),
            })
          }
        >
          <option value="none">{t("emberEditor.noInstaller")}</option>
          <option value="script">{t("emberEditor.useInstaller")}</option>
          <option value="steamcmd">{t("emberEditor.steamcmd")}</option>
        </Select>
      </FormField>
      {installer?.type === "steamcmd" && (
        <>
          <FormField label={t("emberEditor.depotPlatform")}>
            <Select<"linux" | "windows">
              value={installer.platform ?? "linux"}
              onValueChange={(platform) =>
                patch({
                  installer:
                    platform === "linux"
                      ? { type: "steamcmd", app_id: installer.app_id }
                      : { ...installer, platform },
                })
              }
            >
              <option value="linux">{t("emberEditor.depotLinux")}</option>
              <option value="windows">{t("emberEditor.depotWindows")}</option>
            </Select>
          </FormField>
          <EditorText
            label={t("emberEditor.steamAppID")}
            required
            pattern="[1-9][0-9]{0,9}"
            maxLength={10}
            value={installer.app_id ? String(installer.app_id) : ""}
            onChange={(text) => {
              if (/^\d{0,10}$/.test(text))
                patch({ installer: { ...installer, app_id: Number(text) } });
            }}
          />
        </>
      )}
      {installer && !installer.type && (
        <>
          <EditorText
            label={t("emberEditor.installerImage")}
            value={installer.image}
            required
            onChange={(image) => patch({ installer: { ...installer, image } })}
          />
          <FormField label={t("emberEditor.entrypoint")}>
            <Select
              value={installer.entrypoint}
              onValueChange={(entrypoint) =>
                patch({ installer: { ...installer, entrypoint } })
              }
            >
              {["sh", "bash", "ash", "/bin/sh", "/bin/bash", "/bin/ash"].map(
                (shell) => (
                  <option key={shell} value={shell}>
                    {shell}
                  </option>
                ),
              )}
            </Select>
          </FormField>
          <EditorText
            label={t("emberEditor.installScript")}
            value={installer.script}
            required
            multiline
            onChange={(script) =>
              patch({ installer: { ...installer, script } })
            }
          />
        </>
      )}
    </div>
  );
}
