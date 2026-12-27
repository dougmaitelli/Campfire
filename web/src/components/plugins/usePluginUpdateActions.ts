import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  checkPluginUpdate,
  downloadPluginUpdate,
  previewPlugin,
  type Plugin,
  type PluginPreview,
  type PluginUpdate,
} from "../../api/plugins";
import type { ActionMenuItem } from "../forms/ActionMenu";

export interface PluginDownload extends PluginPreview {
  digest: string;
}

type PluginReview = "update" | "rollback" | PluginDownload;

export interface PluginUpdateControls {
  status: PluginUpdate | undefined;
  checking: boolean;
  onChange: (status: PluginUpdate) => void;
}

export function usePluginUpdateActions({
  plugin,
  updates,
  disabled,
  perform,
  confirmDiscard,
}: {
  plugin: Plugin;
  updates: PluginUpdateControls;
  disabled: boolean;
  perform: (work: () => Promise<void>) => Promise<void>;
  confirmDiscard: (() => Promise<boolean>) | undefined;
}) {
  const { t } = useTranslation();
  const { manifest, revision } = plugin;
  const { status, checking, onChange } = updates;
  const [review, setReview] = useState<PluginReview>();
  const [pending, setPending] = useState<"check" | "review">();
  const [checkedAt, setCheckedAt] = useState<number>();
  const available = status?.available && !status.error;
  const actions: ActionMenuItem[] = [];

  async function check() {
    setCheckedAt(undefined);
    setPending("check");
    await perform(async () => {
      const result = await checkPluginUpdate({ id: manifest.id, revision });
      onChange(result);
      setCheckedAt(result.checked_at);
    });
    setPending(undefined);
  }

  async function openReview(source: "update" | "rollback" | "publisher") {
    // The package drawer replaces the current tab, including its settings form.
    if (confirmDiscard && !(await confirmDiscard())) return;
    setCheckedAt(undefined);
    if (source !== "publisher") {
      setReview(source);
      return;
    }
    if (!status?.digest) return;
    const { digest } = status;
    setPending("review");
    await perform(async () => {
      const file = await downloadPluginUpdate(status, digest);
      const preview = await previewPlugin(file, manifest);
      setReview({ ...preview, digest });
    });
    setPending(undefined);
  }

  if (available)
    actions.push({
      label: t("plugins.reviewUpdate"),
      icon: "download",
      disabled: disabled || checking || !status.digest,
      onSelect: () => void openReview("publisher"),
    });
  if (manifest.update_url)
    actions.push({
      label: t("plugins.checkForUpdates"),
      icon: "search",
      disabled: disabled || checking,
      onSelect: () => void check(),
    });
  if (plugin.state !== "enabled") {
    actions.push({
      label: t("plugins.updateFromFile"),
      icon: "upload",
      disabled,
      onSelect: () => void openReview("update"),
    });
    if (plugin.previous_manifest)
      actions.push({
        label: t("plugins.rollback"),
        icon: "restart",
        disabled,
        onSelect: () => void openReview("rollback"),
      });
  }

  return {
    actions,
    available,
    review,
    closeReview: () => setReview(undefined),
    checkResult: status?.checked_at === checkedAt ? status : undefined,
    clearCheckResult: () => setCheckedAt(undefined),
    progress:
      pending &&
      t(
        pending === "check" ? "plugins.checkingUpdates" : "plugins.downloading",
      ),
  };
}
