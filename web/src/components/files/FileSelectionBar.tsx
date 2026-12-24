import { useTranslation } from "react-i18next";
import { Button } from "../forms/Button";
import { ActionGroup } from "../layout/ActionGroup";
import { NavigationIcon } from "../navigation/NavigationIcon";

export function FileSelectionBar({
  count,
  canClear,
  writable,
  onClear,
  onPermissions,
  onMove,
  onArchive,
  onDelete,
}: {
  count: number;
  canClear: boolean;
  writable: boolean;
  onClear: () => void;
  onPermissions: () => void;
  onMove: () => void;
  onArchive: () => void;
  onDelete: (() => void) | undefined;
}) {
  const { t } = useTranslation();
  const disabled = !writable || count === 0;
  const selectedCount = t("serverFileBrowser.selectedCount", { count });
  const fileActionLabels = {
    permissions: t("serverFileBrowser.permissions"),
    move: t("serverFileBrowser.move"),
    archive: t("serverFileBrowser.archiveSelected"),
    delete: t("common.delete"),
  };
  return (
    <div
      className="file-selection-bar page-inset"
      role="group"
      aria-label={t("common.actions")}
    >
      <span className="file-selection-count">
        <span className="visually-hidden">{selectedCount}</span>
        <span className="file-selection-full" aria-hidden="true">
          {selectedCount}
        </span>
        <span className="file-selection-compact" aria-hidden="true">
          {count}
        </span>
      </span>
      <ActionGroup className="file-bulk-actions">
        <Button
          aria-label={t("table.clearSelection")}
          title={t("table.clearSelection")}
          disabled={!canClear || count === 0}
          onClick={onClear}
        >
          <NavigationIcon name="close" />
          <span className="file-action-label">{t("table.clearSelection")}</span>
        </Button>
        <Button
          aria-label={fileActionLabels.permissions}
          title={fileActionLabels.permissions}
          disabled={disabled}
          onClick={onPermissions}
        >
          <NavigationIcon name="permissions" />
          <span className="file-action-label">
            {fileActionLabels.permissions}
          </span>
        </Button>
        <Button
          aria-label={fileActionLabels.move}
          title={fileActionLabels.move}
          disabled={disabled}
          onClick={onMove}
        >
          <NavigationIcon name="move" />
          <span className="file-action-label">{fileActionLabels.move}</span>
        </Button>
        <Button
          aria-label={fileActionLabels.archive}
          title={fileActionLabels.archive}
          disabled={disabled}
          onClick={onArchive}
        >
          <NavigationIcon name="compress" />
          <span className="file-action-label">{fileActionLabels.archive}</span>
        </Button>
        {onDelete && (
          <Button
            className="file-bulk-delete"
            aria-label={fileActionLabels.delete}
            title={fileActionLabels.delete}
            disabled={disabled}
            onClick={onDelete}
          >
            <NavigationIcon name="delete" />
            <span className="file-action-label">{fileActionLabels.delete}</span>
          </Button>
        )}
      </ActionGroup>
    </div>
  );
}
