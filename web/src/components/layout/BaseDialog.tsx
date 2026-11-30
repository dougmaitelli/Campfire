import { useEffect, useId, useRef, type ComponentPropsWithoutRef } from "react";
import { createPortal } from "react-dom";

import { useTranslation } from "react-i18next";
import { Button } from "../forms/Button";
import { NavigationIcon } from "../navigation/NavigationIcon";
import "./confirm-dialog.css";

export interface BaseDialogProps extends Omit<
  ComponentPropsWithoutRef<"dialog">,
  "open" | "onCancel" | "onClose" | "onClick"
> {
  heading?: string;
  onClose: () => void;
  busy: boolean;
  open?: boolean;
  portal?: boolean;
  initialFocus?: string;
  selectInitialText?: boolean;
  dismissOnBackdrop?: boolean;
}

// Specialized dialogs share native modality, focus, and dismissal behavior.
export function BaseDialog({
  onClose,
  busy,
  open = true,
  portal = false,
  initialFocus = "input, textarea",
  selectInitialText = false,
  dismissOnBackdrop = false,
  heading,
  children,
  ...props
}: BaseDialogProps) {
  const { t } = useTranslation();
  const headingId = useId();
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = ref.current;
    if (!dialog || !open) return;
    dialog.showModal();
    const target = dialog.querySelector<HTMLElement>(initialFocus);
    target?.focus();
    if (
      selectInitialText &&
      (target instanceof HTMLInputElement ||
        target instanceof HTMLTextAreaElement)
    )
      target.select();
    return () => dialog.close();
  }, [open, initialFocus, selectInitialText]);
  const dialog = (
    <dialog
      {...props}
      aria-labelledby={
        heading !== undefined ? headingId : props["aria-labelledby"]
      }
      ref={ref}
      onCancel={(event) => {
        event.preventDefault();
        event.stopPropagation();
        if (!busy) onClose();
      }}
      onClose={(event) => {
        event.stopPropagation();
      }}
      onClick={(event) => {
        event.stopPropagation();
        if (dismissOnBackdrop && !busy && event.target === event.currentTarget)
          onClose();
      }}
    >
      {heading !== undefined && (
        <div className="confirm-dialog-header">
          <h2 id={headingId}>{heading}</h2>
          <Button
            type="button"
            iconOnly
            className="confirm-dialog-close"
            aria-label={t("common.close")}
            disabled={busy}
            onClick={onClose}
          >
            <NavigationIcon name="close" />
          </Button>
        </div>
      )}
      {children}
    </dialog>
  );
  return portal ? createPortal(dialog, document.body) : dialog;
}
