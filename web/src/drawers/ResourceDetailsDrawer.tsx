import { useTranslation } from "react-i18next";
import type { ReactNode } from "react";
import { Button } from "../components/forms/Button";
import type { ActionMenuItem } from "../components/forms/ActionMenu";
import { ContentState } from "../components/layout/ContentState";
import { InlineMessage } from "../components/status/InlineMessage";
import { Drawer } from "../components/layout/Drawer";
import { DrawerDeleteButton } from "../components/layout/DrawerDeleteButton";

export interface DetailViewProps {
  title: ReactNode;
  onClose: () => void;
  onEdit?: (() => void) | undefined;
  editDisabled?: boolean;
  onDelete?: (() => void) | undefined;
  deleteDisabled?: boolean;
  deleting?: boolean;
  actionError?: string | null;
}

interface Props extends DetailViewProps {
  description?: string;
  editLabel?: string;
  loading?: boolean;
  error?: string | null | undefined;
  children?: ReactNode;
  actions?: ActionMenuItem[] | undefined;
  headingActions?: ReactNode;
  busy?: boolean;
  contentClassName?: string;
}

// Presentation only: callers supply the content, status and already-resolved actions.
export function ResourceDetailsDrawer({
  title,
  description,
  editLabel,
  loading = false,
  error,
  children,
  onClose,
  onEdit,
  editDisabled = false,
  onDelete,
  deleteDisabled = false,
  deleting = false,
  busy = deleting,
  actionError,
  actions,
  headingActions,
  contentClassName,
}: Props) {
  const { t } = useTranslation();
  return (
    <Drawer
      title={title}
      {...(description && { description })}
      busy={busy}
      onClose={onClose}
      actions={actions}
      headingActions={headingActions}
      footerLeft={
        <Button type="button" disabled={busy} onClick={onClose}>
          {t("common.close")}
        </Button>
      }
      footerRight={
        <>
          <DrawerDeleteButton
            onDelete={onDelete}
            disabled={loading || deleteDisabled}
            deleting={deleting}
          />
          {onEdit && (
            <Button
              type="button"
              variant="primary"
              disabled={loading || editDisabled || busy}
              onClick={onEdit}
            >
              {editLabel ?? t("common.edit")}
            </Button>
          )}
        </>
      }
    >
      <div
        className={
          contentClassName
            ? `panel-content ${contentClassName}`
            : "panel-content"
        }
      >
        {actionError && (
          <InlineMessage role="alert">{actionError}</InlineMessage>
        )}
        {error && <InlineMessage role="alert">{error}</InlineMessage>}
        {loading && (
          <ContentState
            loading
            resource={t("resourceDetailsDrawer.details")}
            compact
          />
        )}
        {children}
      </div>
    </Drawer>
  );
}
