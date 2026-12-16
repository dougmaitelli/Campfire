import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import "./panel.css";

interface PanelProps {
  title: ReactNode;
  className?: string;
  description?: string | undefined;
  headingID?: string;
  headingActions?: ReactNode;
  leading?: ReactNode;
  children: ReactNode;
  footerLeft?: ReactNode;
  footerRight?: ReactNode;
}

export function Panel({
  title,
  className,
  description,
  headingID,
  headingActions,
  leading,
  children,
  footerLeft,
  footerRight,
}: PanelProps) {
  const generatedID = useId();
  const id = headingID ?? generatedID;
  const { t } = useTranslation();
  return (
    <section
      className={className ? `panel ${className}` : "panel"}
      aria-labelledby={id}
    >
      {leading && <div className="panel-leading page-inset">{leading}</div>}
      <header className="panel-heading">
        <div className="panel-heading-content page-inset">
          <div>
            <h2 id={id} className="panel-title">
              {title}
            </h2>
            {description && <p id={`${id}-description`}>{description}</p>}
          </div>
          {headingActions != null && (
            <div
              className="panel-heading-actions"
              role="group"
              aria-label={t("common.actions")}
            >
              {headingActions}
            </div>
          )}
        </div>
      </header>
      <div className="panel-content-area">{children}</div>
      {(footerLeft != null || footerRight != null) && (
        <footer className="panel-footer">
          <div className="panel-footer-content page-inset">
            <div className="panel-footer-left">{footerLeft}</div>
            <div className="panel-footer-right">{footerRight}</div>
          </div>
        </footer>
      )}
    </section>
  );
}
